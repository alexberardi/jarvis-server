package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/alexberardi/jarvis-server/internal/modules/auth"
	ccmod "github.com/alexberardi/jarvis-server/internal/modules/cc"
	"github.com/alexberardi/jarvis-server/internal/platform/config"
)

// runCamera is `jarvisd camera add`: register a camera's local RTSP stream so members can
// watch it in the app. shortcut: a CLI until the admin setup page exists (docs/cc/camera-link.md
// plan task 7).
func runCamera(ctx context.Context, args []string, stdout io.Writer) error {
	usage := "usage: jarvisd camera add --household ID --name NAME rtsp://user:pass@host:554/path"
	if len(args) == 0 || args[0] != "add" {
		return errors.New(usage)
	}
	fs := flag.NewFlagSet("camera add", flag.ContinueOnError)
	fs.SetOutput(stdout)
	hh := fs.String("household", "", "household id")
	name := fs.String("name", "", "camera name shown in the app")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if *hh == "" || fs.NArg() != 1 {
		return errors.New(usage)
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	deps, err := openDeps(ctx)
	if err != nil {
		return err
	}
	defer deps.DB.Close()
	dir, err := auth.ReadDirectory(ctx, deps.DB.Read)
	if err != nil {
		return err
	}
	if _, ok := dir.Households[*hh]; !ok {
		return fmt.Errorf("no household %q", *hh)
	}
	id, err := ccmod.AddCamera(ctx, deps.DB, cfg.Home, *hh, *name, fs.Arg(0))
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "camera %q added (device %s)\n", *name, id)
	return nil
}
