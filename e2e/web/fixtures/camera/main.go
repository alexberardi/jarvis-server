// camera is a disposable RTSP camera for the browser suite: it loops cameratest's embedded clip
// in real time so a test can watch it through jarvisd (no ffmpeg needed). It has a speaker (an
// ONVIF backchannel). It prints its rtsp:// URL on stdout once it serves, then "heard" the first
// time something other than silence reaches the speaker, and stops on SIGTERM or SIGINT.
package main

import (
	"fmt"
	"net"
	"os"
	"os/signal"
	"slices"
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
	url, heard, stop, err := cameratest.ServeSpeakerAddr(addr)
	if err != nil {
		return err
	}
	defer stop()
	fmt.Println(url)
	go func() {
		for p := range heard {
			if slices.ContainsFunc(p, func(b byte) bool { return b != 0xFF && b != 0x7F }) { // mu-law silence is 0xFF/0x7F
				fmt.Println("heard")
				for range heard { // keep draining
				}
			}
		}
	}()
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT)
	<-sig
	return nil
}
