//go:build !windows

package serverbrowser

import (
	"os"
	"os/exec"
	"syscall"
)

const pipeSupported = true

// startProcess runs Chromium with the debugging pipe on fds 3 (its input) and 4 (its output), in
// a process group of its own so stopping it stops its renderers too.
func startProcess(bin string, args []string) (*process, *Conn, error) {
	inR, inW, err := os.Pipe()
	if err != nil {
		return nil, nil, err
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		inR.Close()
		inW.Close()
		return nil, nil, err
	}
	cmd := exec.Command(bin, args...)
	t := &tail{}
	cmd.Stdout, cmd.Stderr = t, t
	cmd.ExtraFiles = []*os.File{inR, outW}
	cmd.SysProcAttr = sysProcAttr()
	if err := cmd.Start(); err != nil {
		inR.Close()
		inW.Close()
		outR.Close()
		outW.Close()
		return nil, nil, err
	}
	inR.Close()
	outW.Close()
	p := &process{cmd: cmd, done: make(chan struct{}), out: t}
	go func() {
		cmd.Wait()
		inW.Close()
		outR.Close()
		close(p.done)
	}()
	return p, NewConn(inW, outR), nil
}

func terminate(cmd *exec.Cmd) { syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM) }
func kill(cmd *exec.Cmd)      { syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
