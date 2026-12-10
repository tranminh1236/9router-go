package tunnel

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

func TestTailscaleDaemonStatusCommand(t *testing.T) {
	find, run := tailscaleBinFn, tailscaleExecFn
	t.Cleanup(func() { tailscaleBinFn, tailscaleExecFn = find, run })
	for _, tc := range []struct {
		name, bin, reply string
		err              error
		want             bool
	}{
		{name: "not-installed"},
		{name: "daemon-down", bin: "fixture-tailscale", err: errors.New("fixture socket absent")},
		{name: "logged-out", bin: "fixture-tailscale", reply: `{"BackendState":"NeedsLogin"}`},
		{name: "bad-status", bin: "fixture-tailscale", reply: "not JSON"},
		{name: "running", bin: "fixture-tailscale", reply: `{"BackendState":"Running"}`, want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tailscaleBinFn = func() string { return tc.bin }
			called := false
			tailscaleExecFn = func(ctx context.Context, bin string, args ...string) ([]byte, error) {
				called = true
				if bin != tc.bin || !reflect.DeepEqual(args, []string{"status", "--json"}) {
					t.Fatalf("unexpected process invocation: %s %v", bin, args)
				}
				if _, ok := ctx.Deadline(); !ok {
					t.Fatal("status probe lacks a deadline")
				}
				return []byte(tc.reply), tc.err
			}
			if got := TailscaleDaemonUp(t.Context()); got != tc.want || called != (tc.bin != "") {
				t.Fatalf("daemon up = %t, command called = %t", got, called)
			}
		})
	}
}
