// Command hubcall sends one request to a hub the way the app does: signed
// with the key in DEVMACHINE_STATE, or with a bearer token when HUBCALL_TOKEN is set.
// The acceptance scenarios use it for the writes no CLI command sends through
// a hub. It prints the answer and fails on a status of 300 or more.
//
//	go run ./scripts/accept/hubcall POST http://127.0.0.1:7433/v1/workspaces/alice/sessions '{"name":"x"}'
package main

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/mydevmachine/devmachine/internal/auth"
	"github.com/mydevmachine/devmachine/internal/device"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) < 2 || len(args) > 3 {
		return fmt.Errorf("usage: hubcall <method> <url> [body]")
	}
	var body []byte
	if len(args) == 3 {
		body = []byte(args[2])
	}
	req, err := http.NewRequest(args[0], args[1], bytes.NewReader(body))
	if err != nil {
		return err
	}
	if len(body) > 0 {
		req.Header.Set("Content-Type", "application/json")
	}
	if token := os.Getenv("HUBCALL_TOKEN"); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	} else {
		dir, err := device.Dir()
		if err != nil {
			return err
		}
		signer, err := device.Key(dir)
		if err != nil {
			return err
		}
		if err := auth.Sign(req, signer, body, time.Now()); err != nil {
			return err
		}
	}
	client := &http.Client{Timeout: time.Minute}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	fmt.Println(string(out))
	if resp.StatusCode >= 300 {
		return fmt.Errorf("the hub answered %s", resp.Status)
	}
	return nil
}
