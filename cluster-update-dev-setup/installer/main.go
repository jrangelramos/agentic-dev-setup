// Command dev-setup is a one-shot installer for the cluster-update-dev-setup web app.
// It asks for a cluster login command, applies the deploy manifest from GitHub,
// waits for the in-cluster build to finish, and prints the URL to open.
package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

// Overridable at build time via -ldflags for the pre-built (dev-setup-pre) variant.
//
//	-X main.manifestURL=<...setup-pre.yaml>  -X main.prebuilt=1
var (
	manifestURL = "https://raw.githubusercontent.com/jrangelramos/agentic-dev-setup/main/cluster-update-dev-setup/deploy/setup.yaml"
	prebuilt    = "" // non-empty => pre-built image, no in-cluster build
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "\n✗ %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	fmt.Println("Setting up cluster-update-dev-setup for you.")
	fmt.Println()

	server, token, err := readLogin(os.Stdin)
	if err != nil {
		return err
	}

	c, err := newCluster(server, token)
	if err != nil {
		return err
	}
	fmt.Printf("✓ Using cluster %s\n\n", server)

	fmt.Printf("→ Downloading manifest\n   %s\n", manifestURL)
	manifest, err := fetch(manifestURL)
	if err != nil {
		return err
	}

	ctx := context.Background()
	fmt.Println("→ Applying resources...")
	if err := c.apply(ctx, os.Stdout, manifest); err != nil {
		return err
	}

	msg, timeout := "Building the app in the cluster (this takes 3–5 minutes)", 12*time.Minute
	if prebuilt != "" {
		msg, timeout = "Starting the app (pulling the image)", 5*time.Minute
	}
	fmt.Printf("\n→ %s...\n", msg)
	if err := c.waitReady(ctx, os.Stdout, timeout); err != nil {
		return fmt.Errorf("app did not become ready: %w", err)
	}

	url, err := c.routeURL(ctx)
	if err != nil {
		return err
	}
	fmt.Printf("\n✓ Ready! Opening %s\n", url)
	if err := openBrowser(url); err != nil {
		fmt.Println("  (could not open a browser automatically — open the link above yourself)")
	}
	fmt.Print("\nHit Enter to close this app.")
	bufio.NewReader(os.Stdin).ReadString('\n')
	return nil
}

// openBrowser opens url in the default browser (macOS/Linux), detached.
func openBrowser(url string) error {
	cmd := "xdg-open"
	if runtime.GOOS == "darwin" {
		cmd = "open"
	}
	return exec.Command(cmd, url).Start()
}

// readLogin prompts for and parses an `oc login` command into server and token.
func readLogin(in io.Reader) (server, token string, err error) {
	fmt.Println("Paste your cluster login command and press Enter.")
	fmt.Println("(OpenShift console → top-right user menu → Copy login command → Display Token)")
	fmt.Print("> ")
	line, err := bufio.NewReader(in).ReadString('\n')
	if err != nil && line == "" {
		return "", "", fmt.Errorf("reading login command: %w", err)
	}
	return parseLogin(line)
}

// parseLogin extracts --server and --token from an `oc login ...` command,
// also accepting a bare server URL argument.
func parseLogin(line string) (server, token string, err error) {
	fields := strings.Fields(line)
	for i := 0; i < len(fields); i++ {
		f := fields[i]
		switch {
		case strings.HasPrefix(f, "--token="):
			token = strings.TrimPrefix(f, "--token=")
		case f == "--token" && i+1 < len(fields):
			token, i = fields[i+1], i+1
		case strings.HasPrefix(f, "--server="):
			server = strings.TrimPrefix(f, "--server=")
		case f == "--server" && i+1 < len(fields):
			server, i = fields[i+1], i+1
		case server == "" && (strings.HasPrefix(f, "https://") || strings.HasPrefix(f, "http://")):
			server = f
		}
	}
	if server == "" || token == "" {
		return "", "", fmt.Errorf("could not find --server and --token in the login command")
	}
	return server, token, nil
}

// fetch GETs url and returns its body.
func fetch(url string) ([]byte, error) {
	res, err := http.Get(url)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: %s", url, res.Status)
	}
	return io.ReadAll(res.Body)
}
