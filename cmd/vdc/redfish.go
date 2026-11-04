package main

import (
	"context"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/juansanjose/virtual-datacenter/internal/redfish"
)

// redfishCmd serves the minimal Redfish endpoint in front of the KubeVirt guests.
//
//	vdc redfish serve -namespace virtual-baremetal -listen :9100 -credentials /srv/vdc/virtual-baremetal/redfish.json
func redfishCmd(args []string) int {
	if len(args) == 0 || args[0] != "serve" {
		fmt.Fprint(os.Stderr, "usage: vdc redfish serve [-namespace N] [-listen :9100] [-credentials FILE]\n")
		return 2
	}
	fs := flag.NewFlagSet("redfish serve", flag.ContinueOnError)
	ns := fs.String("namespace", "virtual-baremetal", "namespace holding the VirtualMachines")
	listen := fs.String("listen", ":9100", "address to listen on")
	creds := fs.String("credentials", "/srv/vdc/virtual-baremetal/redfish-credentials", "file holding user\\npassword")
	idle := fs.Duration("power-timeout", 90*time.Second, "how long a power action waits for the guest to change")
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}

	user, pass, err := readCredentials(*creds)
	if err != nil {
		fmt.Fprintf(os.Stderr, "credentials: %v\n", err)
		return 1
	}
	kube, dyn, err := inferenceClients()
	if err != nil {
		fmt.Fprintf(os.Stderr, "cluster access: %v\n", err)
		return 1
	}

	svc := &redfish.Service{
		Backend: &redfish.KubeVirt{Dynamic: dyn, Kube: kube, Namespace: *ns, Timeout: *idle},
		User:    user,
		Pass:    pass,
		Logf: func(format string, a ...interface{}) {
			fmt.Printf("%s  "+format+"\n", append([]interface{}{time.Now().UTC().Format("15:04:05")}, a...)...)
		},
	}

	srv := &http.Server{Addr: *listen, Handler: svc.Handler(), ReadHeaderTimeout: 10 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go func() {
		<-ctx.Done()
		shut, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shut)
	}()

	fmt.Printf("redfish: namespace %s, listening on %s, credentials from %s\n", *ns, *listen, *creds)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		fmt.Fprintf(os.Stderr, "http: %v\n", err)
		return 1
	}
	return 0
}

// readCredentials reads "user\npassword" from a file on the Proxmox pool. Credentials never live in the
// repository: a BMC password in git is a password in every clone and every backup.
func readCredentials(path string) (string, string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", "", err
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) < 2 || strings.TrimSpace(lines[0]) == "" || strings.TrimSpace(lines[1]) == "" {
		return "", "", fmt.Errorf("%s must hold a user and a password on separate lines", path)
	}
	return strings.TrimSpace(lines[0]), strings.TrimSpace(lines[1]), nil
}
