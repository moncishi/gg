package tracer

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"

	"github.com/mzz2017/gg/dialer"
	"github.com/sirupsen/logrus"
)

func stoppedWaitStatus(sig syscall.Signal) syscall.WaitStatus {
	return syscall.WaitStatus((int(sig) << 8) | 0x7f)
}

func exitedWaitStatus(code int) syscall.WaitStatus {
	return syscall.WaitStatus(code << 8)
}

func signaledWaitStatus(sig syscall.Signal) syscall.WaitStatus {
	return syscall.WaitStatus(int(sig))
}

func TestInitTracee_NormalStoppedSIGTRAP(t *testing.T) {
	const pid = 12345
	const opts = syscall.PTRACE_O_TRACECLONE | syscall.PTRACE_O_TRACEEXEC

	var waitPID, waitOpts int
	var setOptsPID, setOptsVal int
	var syscallPID, syscallSig int
	var setOptsCalled, syscallCalled bool

	ops := ptraceInitOps{
		wait4: func(p int, wstatus *syscall.WaitStatus, o int, _ *syscall.Rusage) (int, error) {
			waitPID = p
			waitOpts = o
			*wstatus = stoppedWaitStatus(syscall.SIGTRAP)
			return p, nil
		},
		ptraceSetOptions: func(p int, o int) error {
			setOptsCalled = true
			setOptsPID = p
			setOptsVal = o
			return nil
		},
		ptraceSyscall: func(p int, sig int) error {
			syscallCalled = true
			syscallPID = p
			syscallSig = sig
			return nil
		},
	}

	code, done, err := initTracee(pid, opts, ops)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if done {
		t.Fatalf("expected done=false, got true (exitCode=%d)", code)
	}
	if code != 0 {
		t.Fatalf("expected exitCode=0, got %d", code)
	}
	if waitPID != pid || waitOpts != 0 {
		t.Fatalf("wait4 called with (%d, %d), want (%d, 0)", waitPID, waitOpts, pid)
	}
	if !setOptsCalled || setOptsPID != pid || setOptsVal != opts {
		t.Fatalf("ptraceSetOptions called=%v (%d, %d), want (true, %d, %d)", setOptsCalled, setOptsPID, setOptsVal, pid, opts)
	}
	if !syscallCalled || syscallPID != pid || syscallSig != 0 {
		t.Fatalf("ptraceSyscall called=%v (%d, %d), want (true, %d, 0)", syscallCalled, syscallPID, syscallSig, pid)
	}
}

func TestInitTracee_EINTRRetry(t *testing.T) {
	waitCalls := 0
	ops := ptraceInitOps{
		wait4: func(p int, wstatus *syscall.WaitStatus, _ int, _ *syscall.Rusage) (int, error) {
			waitCalls++
			if waitCalls <= 2 {
				return -1, syscall.EINTR
			}
			*wstatus = stoppedWaitStatus(syscall.SIGTRAP)
			return p, nil
		},
		ptraceSetOptions: func(int, int) error { return nil },
		ptraceSyscall:    func(int, int) error { return nil },
	}

	code, done, err := initTracee(42, syscall.PTRACE_O_TRACEEXEC, ops)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if done || code != 0 {
		t.Fatalf("got (code=%d, done=%v), want (0, false)", code, done)
	}
	if waitCalls != 3 {
		t.Fatalf("waitCalls=%d, want 3", waitCalls)
	}
}

func TestInitTracee_StopSignalForwarding(t *testing.T) {
	tests := []struct {
		name    string
		stopSig syscall.Signal
		wantSig int
	}{
		{name: "SIGSTOP suppressed", stopSig: syscall.SIGSTOP, wantSig: 0},
		{name: "SIGWINCH forwarded", stopSig: syscall.SIGWINCH, wantSig: int(syscall.SIGWINCH)},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var gotSig int
			ops := ptraceInitOps{
				wait4: func(p int, wstatus *syscall.WaitStatus, _ int, _ *syscall.Rusage) (int, error) {
					*wstatus = stoppedWaitStatus(tc.stopSig)
					return p, nil
				},
				ptraceSetOptions: func(int, int) error { return nil },
				ptraceSyscall: func(_ int, sig int) error {
					gotSig = sig
					return nil
				},
			}

			code, done, err := initTracee(99, 0, ops)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if done || code != 0 {
				t.Fatalf("got (code=%d, done=%v), want (0, false)", code, done)
			}
			if gotSig != tc.wantSig {
				t.Fatalf("ptraceSyscall signal=%d, want %d", gotSig, tc.wantSig)
			}
		})
	}
}

func TestInitTracee_EarlyExitAndKill(t *testing.T) {
	tests := []struct {
		name     string
		status   syscall.WaitStatus
		wantCode int
	}{
		{name: "exited 42", status: exitedWaitStatus(42), wantCode: 42},
		{name: "signaled SIGKILL", status: signaledWaitStatus(syscall.SIGKILL), wantCode: -1},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			setOptsCalled := false
			syscallCalled := false
			ops := ptraceInitOps{
				wait4: func(p int, wstatus *syscall.WaitStatus, _ int, _ *syscall.Rusage) (int, error) {
					*wstatus = tc.status
					return p, nil
				},
				ptraceSetOptions: func(int, int) error {
					setOptsCalled = true
					return nil
				},
				ptraceSyscall: func(int, int) error {
					syscallCalled = true
					return nil
				},
			}

			code, done, err := initTracee(77, 0, ops)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !done {
				t.Fatalf("expected done=true, got false")
			}
			if code != tc.wantCode {
				t.Fatalf("exitCode=%d, want %d", code, tc.wantCode)
			}
			if setOptsCalled || syscallCalled {
				t.Fatalf("unexpected ptrace calls: setOpts=%v, syscall=%v", setOptsCalled, syscallCalled)
			}
		})
	}
}

func TestInitTracee_Errors(t *testing.T) {
	t.Run("wait4 ECHILD", func(t *testing.T) {
		ops := ptraceInitOps{
			wait4: func(int, *syscall.WaitStatus, int, *syscall.Rusage) (int, error) {
				return -1, syscall.ECHILD
			},
			ptraceSetOptions: func(int, int) error { return nil },
			ptraceSyscall:    func(int, int) error { return nil },
		}
		_, done, err := initTracee(1, 0, ops)
		if !done || !errors.Is(err, syscall.ECHILD) {
			t.Fatalf("got (done=%v, err=%v), want done=true and ECHILD", done, err)
		}
	})

	t.Run("ptraceSetOptions ESRCH", func(t *testing.T) {
		ops := ptraceInitOps{
			wait4: func(p int, wstatus *syscall.WaitStatus, _ int, _ *syscall.Rusage) (int, error) {
				*wstatus = stoppedWaitStatus(syscall.SIGTRAP)
				return p, nil
			},
			ptraceSetOptions: func(int, int) error { return syscall.ESRCH },
			ptraceSyscall:    func(int, int) error { return nil },
		}
		_, done, err := initTracee(1, 0, ops)
		if !done || !errors.Is(err, syscall.ESRCH) {
			t.Fatalf("got (done=%v, err=%v), want done=true and ESRCH", done, err)
		}
	})

	t.Run("ptraceSyscall ESRCH", func(t *testing.T) {
		ops := ptraceInitOps{
			wait4: func(p int, wstatus *syscall.WaitStatus, _ int, _ *syscall.Rusage) (int, error) {
				*wstatus = stoppedWaitStatus(syscall.SIGTRAP)
				return p, nil
			},
			ptraceSetOptions: func(int, int) error { return nil },
			ptraceSyscall:    func(int, int) error { return syscall.ESRCH },
		}
		_, done, err := initTracee(1, 0, ops)
		if !done || !errors.Is(err, syscall.ESRCH) {
			t.Fatalf("got (done=%v, err=%v), want done=true and ESRCH", done, err)
		}
		if err == nil || !strings.Contains(err.Error(), "tracee died unexpectedly") {
			t.Fatalf("expected error to mention 'tracee died unexpectedly', got: %v", err)
		}
	})
}

func TestTracer_RealProcessStartup(t *testing.T) {
	truePath, err := exec.LookPath("true")
	if err != nil {
		t.Fatalf("exec.LookPath(true): %v", err)
	}

	log := logrus.New()
	log.SetLevel(logrus.ErrorLevel)
	d := dialer.NewDialer(nil, false, "test", "test", "")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	tr, err := New(
		ctx,
		truePath,
		[]string{truePath},
		&os.ProcAttr{Env: os.Environ()},
		d,
		false,
		true,
		log,
	)
	if err != nil {
		if errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EACCES) {
			t.Skipf("ptrace not permitted in this environment: %v", err)
		}
		t.Fatalf("tracer.New failed: %v", err)
	}

	code, err := tr.Wait()
	if err != nil {
		t.Fatalf("tracer.Wait failed: %v", err)
	}
	if code != 0 {
		t.Fatalf("tracer.Wait exitCode=%d, want 0", code)
	}
}
