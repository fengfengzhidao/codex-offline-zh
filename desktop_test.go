package main

import (
	"bufio"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestDesktopFlow(t *testing.T) {
	for _, tc := range []struct {
		name, input, want string
		busy, fail        bool
	}{
		{"cancel", "\n", "", false, false},
		{"eof", "", "", false, false},
		{"normal", "y\n", "close patch restart ", false, false},
		{"trayCancel", "y\nn\n", "close ", true, false},
		{"trayForce", "yes\ny\n", "close force patch restart ", true, false},
		{"failure", "y\n", "close patch ", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got string
			app := &desktop{close: func(force bool) error {
				if force {
					got += "force "
					return nil
				}
				got += "close "
				if tc.busy {
					return errors.New("busy")
				}
				return nil
			}, restart: func() error { got += "restart "; return nil }}
			err := activate([]string{"test"}, app, bufio.NewReader(strings.NewReader(tc.input)), func(string) error {
				got += "patch "
				if tc.fail {
					return errors.New("failed")
				}
				return nil
			})
			if got != tc.want || (err == nil) != strings.Contains(tc.want, "restart") {
				t.Fatalf("got %q, err %v", got, err)
			}
		})
	}
}

func TestFirstLaunch(t *testing.T) {
	for _, tc := range []struct{ name, input, want, errText string }{
		{"missing", "", "", "未检测到"},
		{"cancel", "n\n", "", "已取消"},
		{"timeout", "y\n", "launch ", "超时"},
		{"failed", "y\n", "launch ", "启动失败"},
		{"fresh", "y\n", "launch close patch restart ", ""},
		{"existing", "", "patch ", ""},
		{"running", "n\n", "", "已取消"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got string
			running := tc.name == "running"
			ready := tc.name == "existing"
			detect := func() (*desktop, error) {
				if tc.name == "missing" {
					return nil, nil
				}
				if running {
					return &desktop{close: func(bool) error { got += "close "; return nil }, restart: func() error { got += "restart "; return nil }}, nil
				}
				return &desktop{restart: func() error {
					got += "launch "
					running = true
					ready = true
					if tc.name == "failed" {
						return errors.New("failed")
					}
					return nil
				}}, nil
			}
			first := true
			caches := func() []string {
				if first && tc.name == "running" {
					first = false
					ready = true
					return nil
				}
				if ready {
					return []string{"dir"}
				}
				return nil
			}
			reader := bufio.NewReader(strings.NewReader(tc.input))
			timeout := time.Second
			if tc.name == "timeout" {
				timeout = 0
			}
			paths, app, err := prepareWindows(reader, detect, caches, timeout)
			if err == nil {
				err = activate(paths, app, reader, func(string) error { got += "patch "; return nil })
			}
			if got != tc.want || (err == nil) != (tc.errText == "") || (err != nil && !strings.Contains(err.Error(), tc.errText)) {
				t.Fatalf("got %q err %v", got, err)
			}
		})
	}
}
