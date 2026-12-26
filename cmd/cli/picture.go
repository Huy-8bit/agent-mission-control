package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/google/uuid"

	"missioncontrol/internal/collector/ipc"
)

func init() {
	register("send-image", subcommand{summary: "Offer a PNG or JPEG to the person in Telegram: amc send-image [--caption=...] <file>", run: runSendImage})
}

func runSendImage(args []string) int {
	f := flag.NewFlagSet("send-image", flag.ContinueOnError)
	caption := f.String("caption", "", "a short line below the picture")
	if err := f.Parse(args); err != nil {
		return 2
	}
	if f.NArg() != 1 {
		return fail(errors.New("give one file: amc send-image [--caption=...] <file>"))
	}
	path, err := filepath.Abs(f.Arg(0))
	if err != nil {
		return fail(err)
	}
	in := ipc.Picture{Path: path, Caption: *caption}
	if v := os.Getenv(ipc.EnvExecutionID); v != "" {
		id, err := uuid.Parse(v)
		if err != nil {
			return fail(errors.New(ipc.EnvExecutionID + " is not valid"))
		}
		in.ExecutionID = &id
	}
	state, err := ipc.StateDir()
	if err != nil {
		return fail(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 70*time.Second)
	defer cancel()
	if err := ipc.Call(ctx, state, http.MethodPost, "/v1/picture", in, nil); err != nil {
		return fail(fmt.Errorf("the picture was not sent: %w", err))
	}
	fmt.Println("The person was asked in Telegram. The picture goes out when they press the button; do not wait for it.")
	return 0
}
