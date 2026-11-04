package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/dynamic"

	"github.com/juansanjose/virtual-datacenter/api/v1alpha1"
)

// inferenceBench measures a capacity's latency under a declared workload and records the result on the
// object.
//
// Why it exists: spec.serviceObjective.p95LatencyMs is a promise, and a promise nothing measures is a
// comment. The plan asks for a workload and a target *before* the measurement, and a comparison between a
// baseline and an improved placement with a rule that stops or reverts a change which violates the target.
//
// The workload is part of the measurement on purpose. A p95 without its concurrency, prompt and token
// budget cannot be compared to anything, including to itself tomorrow.
type benchResult struct {
	Concurrency int
	Requests    int
	Errors      int
	P50, P95    int64
	Max         int64
	TotalMs     int64
}

func inferenceBench(args []string) int {
	fs := flag.NewFlagSet("inference bench", flag.ContinueOnError)
	name := fs.String("name", "", "InferenceCapacity name")
	ns := fs.String("namespace", "inference", "namespace")
	requests := fs.Int("requests", 12, "requests per measurement")
	concurrency := fs.Int("concurrency", 1, "parallel requests (the baseline policy)")
	compare := fs.String("compare", "", "also measure this concurrency, e.g. 4, and report the tradeoff")
	maxTokens := fs.Int("max-tokens", 16, "tokens per request, so the work is bounded and comparable")
	prompt := fs.String("prompt", "Reply with exactly one word: pong", "the prompt, part of the workload")
	noRecord := fs.Bool("no-record", false, "measure without writing the result into status")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *name == "" {
		fmt.Fprintln(os.Stderr, "usage: vdc inference bench -name <capacity> [-concurrency 1] [-compare 4]")
		return 2
	}

	_, dyn, err := inferenceClients()
	if err != nil {
		fmt.Fprintf(os.Stderr, "cluster access: %v\n", err)
		return 1
	}
	res := dyn.Resource(api.GVR).Namespace(*ns)

	u, err := res.Get(context.Background(), *name, metav1.GetOptions{})
	if err != nil {
		fmt.Fprintf(os.Stderr, "get %s/%s: %v\n", *ns, *name, err)
		return 1
	}
	phase, _, _ := unstructured.NestedString(u.Object, "status", "capacity", "phase")
	if phase != api.PhaseReady {
		fmt.Fprintf(os.Stderr, "%s is %q, not Ready: measuring a capacity that is not serving would time out and look like a model problem\n", *name, phase)
		return 1
	}
	modelName, _, _ := unstructured.NestedString(u.Object, "status", "service", "modelName")
	backendName, _, _ := unstructured.NestedString(u.Object, "status", "backend")
	objective, _, _ := unstructured.NestedInt64(u.Object, "spec", "serviceObjective", "p95LatencyMs")

	// The service name follows the adapter: this is the one place that has to know, and it reads it from
	// status.backend rather than assuming.
	svc := *name
	if backendName == "ray" {
		svc = *name + "-serve-svc"
	}

	local := 18080
	stop, err := portForward(*ns, svc, local)
	if err != nil {
		fmt.Fprintf(os.Stderr, "port-forward to svc/%s: %v\n", svc, err)
		return 1
	}
	defer stop()
	base := fmt.Sprintf("http://127.0.0.1:%d", local)
	if !waitHealthy(base, 60*time.Second) {
		fmt.Fprintf(os.Stderr, "svc/%s never answered /health through the port-forward\n", svc)
		return 1
	}

	fmt.Printf("capacity %s/%s backend %s model %s objective p95 %dms\n", *ns, *name, backendName, modelName, objective)
	var runs []benchResult
	// One unmeasured request before each policy. Without it the policy that runs first pays the cold-start
	// cost and the second looks better for a reason that has nothing to do with the policy.
	_, _ = oneRequest(base, modelName, *prompt, *maxTokens)
	first := runBench(base, modelName, *prompt, *maxTokens, *requests, *concurrency)
	runs = append(runs, first)
	printBench(first)

	if *compare != "" {
		c, err := strconv.Atoi(*compare)
		if err != nil || c < 1 {
			fmt.Fprintf(os.Stderr, "--compare %q is not a positive integer\n", *compare)
			return 2
		}
		_, _ = oneRequest(base, modelName, *prompt, *maxTokens)
		second := runBench(base, modelName, *prompt, *maxTokens, *requests, c)
		runs = append(runs, second)
		printBench(second)
		reportTradeoff(first, second, objective)
	}

	last := runs[len(runs)-1]
	within := objective == 0 || last.P95 <= objective
	if !*noRecord {
		if err := recordMeasurement(res, *name, last, *maxTokens, *prompt, within); err != nil {
			fmt.Fprintf(os.Stderr, "could not record the measurement: %v\n", err)
			return 1
		}
		fmt.Printf("recorded on %s/%s: p95 %dms, withinObjective %v\n", *ns, *name, last.P95, within)
	}
	if objective > 0 && last.P95 > objective {
		fmt.Printf("the measurement violates the objective (%dms > %dms): this is the signal to stop or revert the change that produced it\n", last.P95, objective)
		return 3
	}
	return 0
}

// runBench issues requests at a fixed concurrency and reports percentiles. Requests are independent
// one-shot completions: a streaming or multi-turn workload would measure something else.
func runBench(base, model, prompt string, maxTokens, requests, concurrency int) benchResult {
	if concurrency < 1 {
		concurrency = 1
	}
	lat := make([]int64, 0, requests)
	var mu sync.Mutex
	var wg sync.WaitGroup
	errors := 0
	sem := make(chan struct{}, concurrency)
	start := time.Now()

	for i := 0; i < requests; i++ {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			ms, err := oneRequest(base, model, prompt, maxTokens)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				errors++
				return
			}
			lat = append(lat, ms)
		}()
	}
	wg.Wait()
	total := time.Since(start).Milliseconds()

	r := benchResult{Concurrency: concurrency, Requests: requests, Errors: errors, TotalMs: total}
	if len(lat) == 0 {
		return r
	}
	sort.Slice(lat, func(i, j int) bool { return lat[i] < lat[j] })
	r.P50 = pct(lat, 50)
	r.P95 = pct(lat, 95)
	r.Max = lat[len(lat)-1]
	return r
}

func pct(sorted []int64, p int) int64 {
	if len(sorted) == 0 {
		return 0
	}
	// Nearest-rank: with a dozen samples an interpolated p95 would be a number no sample produced.
	idx := (p*len(sorted) + 99) / 100
	if idx < 1 {
		idx = 1
	}
	if idx > len(sorted) {
		idx = len(sorted)
	}
	return sorted[idx-1]
}

func oneRequest(base, model, prompt string, maxTokens int) (int64, error) {
	body := map[string]interface{}{
		"model":       model,
		"messages":    []map[string]string{{"role": "user", "content": prompt}},
		"max_tokens":  maxTokens,
		"temperature": 0,
	}
	payload, _ := json.Marshal(body)
	start := time.Now()
	req, err := http.NewRequest(http.MethodPost, base+"/v1/chat/completions", bytes.NewReader(payload))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: 300 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if _, err := io.ReadAll(resp.Body); err != nil {
		return 0, err
	}
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return time.Since(start).Milliseconds(), nil
}

func printBench(r benchResult) {
	fmt.Printf("  concurrency %-2d  requests %-3d  errors %-2d  p50 %-5dms  p95 %-5dms  max %-5dms  wall %dms\n",
		r.Concurrency, r.Requests, r.Errors, r.P50, r.P95, r.Max, r.TotalMs)
}

// reportTradeoff is the plan's "compare a baseline placement strategy with the improved policy". Here the
// policy under test is concurrency: batching trades per-request latency for throughput, and the decision
// is which side of the objective that lands on.
func reportTradeoff(baseline, improved benchResult, objective int64) {
	fmt.Println("  comparison:")
	fmt.Printf("    baseline  c=%d: p95 %dms, %d req in %dms (%.2f req/s)\n",
		baseline.Concurrency, baseline.P95, baseline.Requests, baseline.TotalMs,
		float64(baseline.Requests)/seconds(baseline.TotalMs))
	fmt.Printf("    improved  c=%d: p95 %dms, %d req in %dms (%.2f req/s)\n",
		improved.Concurrency, improved.P95, improved.Requests, improved.TotalMs,
		float64(improved.Requests)/seconds(improved.TotalMs))
	switch {
	case objective > 0 && improved.P95 > objective:
		fmt.Printf("    verdict: rejected. The improved policy exceeds the %dms objective (p95 %dms), so it is\n", objective, improved.P95)
		fmt.Println("             not adopted; the baseline is kept and the violation is recorded rather than explained away.")
	case objective > 0 && baseline.P95 <= objective && improved.P95 <= objective:
		fmt.Printf("    verdict: adopted. Both meet the %dms objective, and the improved policy carries %.1fx the\n",
			objective, throughput(improved)/maxf(throughput(baseline), 0.0001))
		fmt.Printf("             throughput at p95 %dms against %dms.\n", improved.P95, baseline.P95)
	case objective > 0 && baseline.P95 > objective:
		fmt.Printf("    verdict: adopted, and the baseline was the one violating the objective (baseline p95 %dms,\n", baseline.P95)
		fmt.Printf("             improved %dms, objective %dms). Keeping the baseline would have meant keeping a\n", improved.P95, objective)
		fmt.Println("             known violation.")
	default:
		fmt.Printf("    verdict: improved p95 %dms against baseline %dms (no objective set).\n", improved.P95, baseline.P95)
	}
}

func seconds(ms int64) float64 { return float64(ms) / 1000.0 }
func throughput(r benchResult) float64 {
	if r.TotalMs == 0 {
		return 0
	}
	return float64(r.Requests-r.Errors) / seconds(r.TotalMs)
}
func maxf(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}

// recordMeasurement writes the result into status.service.measurement. It reads, modifies and writes the
// status subresource, retrying once on conflict: the controller owns the same subresource, and losing the
// measurement to a race would be a silent empty field.
func recordMeasurement(res dynamic.ResourceInterface, name string, r benchResult, maxTokens int, prompt string, within bool) error {
	for attempt := 0; attempt < 3; attempt++ {
		u, err := res.Get(context.Background(), name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		_ = unstructured.SetNestedField(u.Object, time.Now().UTC().Format(time.RFC3339), "status", "service", "measurement", "at")
		_ = unstructured.SetNestedField(u.Object, int64(r.Concurrency), "status", "service", "measurement", "concurrency")
		_ = unstructured.SetNestedField(u.Object, int64(r.Requests), "status", "service", "measurement", "requests")
		_ = unstructured.SetNestedField(u.Object, int64(r.Errors), "status", "service", "measurement", "errors")
		_ = unstructured.SetNestedField(u.Object, r.P50, "status", "service", "measurement", "p50Ms")
		_ = unstructured.SetNestedField(u.Object, r.P95, "status", "service", "measurement", "p95Ms")
		_ = unstructured.SetNestedField(u.Object, r.Max, "status", "service", "measurement", "maxMs")
		_ = unstructured.SetNestedField(u.Object, int64(maxTokens), "status", "service", "measurement", "maxTokens")
		_ = unstructured.SetNestedField(u.Object, prompt, "status", "service", "measurement", "prompt")
		_ = unstructured.SetNestedField(u.Object, within, "status", "service", "measurement", "withinObjective")
		_, err = res.UpdateStatus(context.Background(), u, metav1.UpdateOptions{})
		if err == nil {
			return nil
		}
		if !strings.Contains(err.Error(), "conflict") {
			return err
		}
		time.Sleep(500 * time.Millisecond)
	}
	return fmt.Errorf("could not write the measurement after retries")
}

// portForward shells out to kubectl rather than reimplementing SP
// DY: the binary already requires kubectl for the acceptance scripts, and a
// port-forward is not the interesting part of this.
func portForward(ns, svc string, local int) (func(), error) {
	cmd := exec.Command("kubectl", "-n", ns, "port-forward", "svc/"+svc, fmt.Sprintf("%d:8000", local))
	cmd.Stdout, cmd.Stderr = io.Discard, io.Discard
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	stop := func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	}
	return stop, nil
}

func waitHealthy(base string, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		resp, err := http.Get(base + "/health")
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return true
			}
		}
		time.Sleep(time.Second)
	}
	return false
}
