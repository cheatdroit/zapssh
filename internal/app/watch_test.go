package app

import (
	"context"
	"testing"
	"time"

	"github.com/cheatdroit/zapssh/internal/monitor"
)

const report = "=cpu\ncpu 1 0 0 1 0\n=uptime\n1\n=end\n=cpu\ncpu 2 0 0 2 0\n=uptime\n2\n=end\n"

func TestWatch(t *testing.T) {
	w := setup(t)
	a := w.login(t)
	w.web.Password.Store("right")
	w.web.Report.Store(report)
	add(t, a, w.personal("mine", w.web, ""), nil)
	watch := func(name string) (looks int, err error) {
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		err = Live{}.Watch(ctx, name, func(s monitor.Stats) {
			if looks++; s.CPU != 50 || s.Users == nil || s.Disks == nil {
				t.Errorf("%+v", s)
			}
			cancel()
		})
		return looks, err
	}
	if n, _ := watch("uat/inside"); n != 1 { // with certificates, through a bastion
		t.Errorf("shared server: %d looks", n)
	}
	// Nobody typed the password yet, and watching must not ask for it.
	if n, err := watch("personal/mine"); n != 0 || err == nil || w.web.Tries.Load() != 0 {
		t.Errorf("without a password: %d looks, %v, %d tries", n, err, w.web.Tries.Load())
	}
	a.ask = (&person{answers: map[string][]string{"Password": {"right"}}}).ask
	wantOK(t, a, "personal/mine")
	if n, err := watch("personal/mine"); n != 1 {
		t.Errorf("personal server: %d looks, %v", n, err)
	}
}
