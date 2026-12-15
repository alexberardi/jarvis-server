package serverbrowser

import "os/exec"

const pipeSupported = false

func startProcess(string, []string) (*process, *Conn, error) { return nil, nil, ErrUnsupported }
func terminate(cmd *exec.Cmd)                                { cmd.Process.Kill() }
func kill(cmd *exec.Cmd)                                     { cmd.Process.Kill() }
