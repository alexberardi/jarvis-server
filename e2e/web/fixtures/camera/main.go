// camera is a disposable RTSP camera for the browser suite: it loops cameratest's embedded clip
// in real time so a test can watch it through jarvisd (no ffmpeg needed). It prints its rtsp://
// URL on stdout once it serves, and stops on SIGTERM or SIGINT.
package main

import (
	"fmt"
	"net"
	"os"
	"os/signal"
	"syscall"

	"github.com/alexberardi/jarvis-server/internal/modules/cc/camera/cameratest"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	ln, err := net.Listen("tcp", "127.0.0.1:0") // a free port for the RTSP server
	if err != nil {
		return err
	}
	addr := ln.Addr().String()
	ln.Close()
	url, stop, err := cameratest.ServeAddr(addr)
	if err != nil {
		return err
	}
	defer stop()
	fmt.Println(url)
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT)
	<-sig
	return nil
}
