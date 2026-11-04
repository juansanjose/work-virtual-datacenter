package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"sort"
	"syscall"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	"sigs.k8s.io/yaml"

	"github.com/juansanjose/virtual-datacenter/api/v1alpha1"
	"github.com/juansanjose/virtual-datacenter/internal/capacity/backend"
	"github.com/juansanjose/virtual-datacenter/internal/capacity/controller"
)

// inferenceCmd wires the capacity controller and its client into the one binary this repository ships.
//
//	vdc inference controller [-namespace inference] [-interval 10s]
//	vdc inference once       [-namespace inference]
//	vdc inference submit     -f request.yaml
//	vdc inference status     [name]
//	vdc inference delete     name
func inferenceCmd(args []string) int {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, "usage: vdc inference <controller|once|submit|status|delete> ...\n")
		return 2
	}
	switch args[0] {
	case "controller":
		return inferenceController(args[1:])
	case "once":
		return inferenceOnce(args[1:])
	case "submit":
		return inferenceSubmit(args[1:])
	case "status":
		return inferenceStatus(args[1:])
	case "bench":
		return inferenceBench(args[1:])
	case "delete":
		return inferenceDelete(args[1:])
	}
	fmt.Fprintf(os.Stderr, "unknown inference subcommand %q\n", args[0])
	return 2
}

func inferenceClients() (kubernetes.Interface, dynamic.Interface, error) {
	cfg, err := inferConfig()
	if err != nil {
		return nil, nil, err
	}
	kube, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return nil, nil, err
	}
	dyn, err := dynamic.NewForConfig(cfg)
	if err != nil {
		return nil, nil, err
	}
	return kube, dyn, nil
}

// inferConfig prefers in-cluster credentials and falls back to the kubeconfig the rest of this repo uses,
// so the same binary runs inside a pod and from the host without a second build.
func inferConfig() (*rest.Config, error) {
	if cfg, err := rest.InClusterConfig(); err == nil {
		return cfg, nil
	}
	path := os.Getenv("KUBECONFIG")
	if path == "" {
		path = "/root/kube/existing-cluster.conf"
	}
	return clientcmd.BuildConfigFromFlags("", path)
}

func newReconciler(kube kubernetes.Interface, dyn dynamic.Interface, log func(string, ...interface{})) *controller.Reconciler {
	return &controller.Reconciler{
		Dynamic: dyn,
		Adapters: controller.Adapters{
			VLLM:      &backend.VLLM{Kube: kube, GPUAvailable: controller.GPUAvailable(kube)},
			Ray:       &backend.Ray{Dynamic: dyn, Kube: kube, GPUAvailable: controller.GPUAvailable(kube)},
			Simulator: &backend.Simulator{GPUPerNode: 1},
		},
		Log: log,
	}
}

func inferenceController(args []string) int {
	fs := flag.NewFlagSet("inference controller", flag.ContinueOnError)
	ns := fs.String("namespace", "inference", "namespace to watch")
	interval := fs.Duration("interval", 10*time.Second, "resync interval")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	kube, dyn, err := inferenceClients()
	if err != nil {
		fmt.Fprintf(os.Stderr, "cluster access: %v\n", err)
		return 1
	}
	log := func(format string, a ...interface{}) {
		fmt.Printf("%s  "+format+"\n", append([]interface{}{time.Now().UTC().Format("15:04:05")}, a...)...)
	}
	r := newReconciler(kube, dyn, log)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	fmt.Printf("inference capacity controller: namespace %s, resync %s\n", *ns, *interval)
	for {
		if n, err := r.ReconcileAll(ctx, *ns); err != nil {
			log("pass over %d object(s) ended with: %v", n, err)
		}
		select {
		case <-ctx.Done():
			fmt.Println("stopping")
			return 0
		case <-time.After(*interval):
		}
	}
}

func inferenceOnce(args []string) int {
	fs := flag.NewFlagSet("inference once", flag.ContinueOnError)
	ns := fs.String("namespace", "inference", "namespace to reconcile")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	kube, dyn, err := inferenceClients()
	if err != nil {
		fmt.Fprintf(os.Stderr, "cluster access: %v\n", err)
		return 1
	}
	r := newReconciler(kube, dyn, func(format string, a ...interface{}) {
		fmt.Printf("  "+format+"\n", a...)
	})
	n, err := r.ReconcileAll(context.Background(), *ns)
	if err != nil {
		fmt.Fprintf(os.Stderr, "reconciled %d object(s), last error: %v\n", n, err)
		return 1
	}
	fmt.Printf("reconciled %d object(s)\n", n)
	return 0
}

func inferenceSubmit(args []string) int {
	fs := flag.NewFlagSet("inference submit", flag.ContinueOnError)
	file := fs.String("f", "", "path to an InferenceCapacity YAML")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *file == "" {
		fmt.Fprintln(os.Stderr, "usage: vdc inference submit -f request.yaml")
		return 2
	}
	raw, err := os.ReadFile(*file)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		return 1
	}
	var obj map[string]interface{}
	if err := yaml.Unmarshal(raw, &obj); err != nil {
		fmt.Fprintf(os.Stderr, "not valid YAML: %v\n", err)
		return 1
	}
	u := &unstructured.Unstructured{Object: obj}
	if u.GetKind() != api.Kind || u.GetAPIVersion() != api.Group+"/"+api.Version {
		fmt.Fprintf(os.Stderr, "refusing: expected %s %s/%s, got %s %s\n",
			api.Kind, api.Group, api.Version, u.GetKind(), u.GetAPIVersion())
		return 1
	}
	if u.GetNamespace() == "" {
		u.SetNamespace("inference")
	}
	_, dyn, err := inferenceClients()
	if err != nil {
		fmt.Fprintf(os.Stderr, "cluster access: %v\n", err)
		return 1
	}
	res := dyn.Resource(api.GVR).Namespace(u.GetNamespace())
	out, err := res.Create(context.Background(), u, metav1.CreateOptions{})
	if apierrors.IsAlreadyExists(err) {
		// Submitting the same request twice is a legitimate thing to do: it must not create a second one.
		existing, gerr := res.Get(context.Background(), u.GetName(), metav1.GetOptions{})
		if gerr != nil {
			fmt.Fprintf(os.Stderr, "%v\n", gerr)
			return 1
		}
		fmt.Printf("already exists: %s/%s (generation %d)\n", existing.GetNamespace(), existing.GetName(), existing.GetGeneration())
		return 0
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "create: %v\n", err)
		return 1
	}
	fmt.Printf("created %s/%s\n", out.GetNamespace(), out.GetName())
	return 0
}

func inferenceStatus(args []string) int {
	fs := flag.NewFlagSet("inference status", flag.ContinueOnError)
	ns := fs.String("namespace", "inference", "namespace")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	_, dyn, err := inferenceClients()
	if err != nil {
		fmt.Fprintf(os.Stderr, "cluster access: %v\n", err)
		return 1
	}
	res := dyn.Resource(api.GVR).Namespace(*ns)
	var items []unstructured.Unstructured
	if fs.NArg() > 0 {
		u, err := res.Get(context.Background(), fs.Arg(0), metav1.GetOptions{})
		if err != nil {
			fmt.Fprintf(os.Stderr, "%v\n", err)
			return 1
		}
		items = []unstructured.Unstructured{*u}
	} else {
		list, err := res.List(context.Background(), metav1.ListOptions{})
		if err != nil {
			fmt.Fprintf(os.Stderr, "%v\n", err)
			return 1
		}
		items = list.Items
	}
	if len(items) == 0 {
		fmt.Printf("no %s objects in %s\n", api.Kind, *ns)
		return 0
	}
	for _, u := range items {
		phase, _, _ := unstructured.NestedString(u.Object, "status", "capacity", "phase")
		bk, _, _ := unstructured.NestedString(u.Object, "status", "backend")
		sim, _, _ := unstructured.NestedBool(u.Object, "status", "simulated")
		endpoint, _, _ := unstructured.NestedString(u.Object, "status", "service", "endpoint")
		desired, _, _ := unstructured.NestedInt64(u.Object, "status", "capacity", "desired")
		ready, _, _ := unstructured.NestedInt64(u.Object, "status", "capacity", "ready")
		observed, _, _ := unstructured.NestedInt64(u.Object, "status", "observedGeneration")
		ttr, _, _ := unstructured.NestedInt64(u.Object, "status", "service", "timeToReadySeconds")

		fmt.Printf("%s/%s  generation %d (observed %d)\n", u.GetNamespace(), u.GetName(), u.GetGeneration(), observed)
		fmt.Printf("  phase %-22s backend %-10s simulated %v  ready %d/%d\n", orDash(phase), orDash(bk), sim, ready, desired)
		if endpoint != "" {
			fmt.Printf("  endpoint %s\n", endpoint)
		}
		if ttr > 0 {
			fmt.Printf("  time to ready %ds\n", ttr)
		}
		conds, _, _ := unstructured.NestedSlice(u.Object, "status", "conditions")
		names := make([]string, 0, len(conds))
		byName := map[string]map[string]interface{}{}
		for _, c := range conds {
			if m, ok := c.(map[string]interface{}); ok {
				name, _ := m["type"].(string)
				names = append(names, name)
				byName[name] = m
			}
		}
		sort.Strings(names)
		for _, n := range names {
			m := byName[n]
			fmt.Printf("  %-22s %-5v %v: %v (gen %v)\n", n, m["status"], m["reason"], m["message"], m["observedGeneration"])
		}
		hist, _, _ := unstructured.NestedSlice(u.Object, "status", "history")
		if len(hist) > 0 {
			fmt.Printf("  history:\n")
			for _, h := range hist {
				if m, ok := h.(map[string]interface{}); ok {
					fmt.Printf("    %v  gen %v  %-22v %v\n", m["at"], m["generation"], m["phase"], m["reason"])
				}
			}
		}
	}
	return 0
}

func inferenceDelete(args []string) int {
	if len(args) < 1 {
		fmt.Fprintln(os.Stderr, "usage: vdc inference delete <name> [-namespace inference]")
		return 2
	}
	name := args[0]
	ns := "inference"
	for i := 1; i < len(args); i++ {
		if args[i] == "-namespace" && i+1 < len(args) {
			ns = args[i+1]
		}
	}
	_, dyn, err := inferenceClients()
	if err != nil {
		fmt.Fprintf(os.Stderr, "cluster access: %v\n", err)
		return 1
	}
	if err := dyn.Resource(api.GVR).Namespace(ns).Delete(context.Background(), name, metav1.DeleteOptions{}); err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		return 1
	}
	fmt.Printf("requested deletion of %s/%s: the finalizer removes the backend before the object goes\n", ns, name)
	return 0
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
