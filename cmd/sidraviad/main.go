package main

import (
	"fmt"
	"os"

	"sidravia/internal/background/logdirectory"
	"sidravia/internal/daemon"
	"sidravia/internal/installation/startgate"
)

// Set via ldflags.
var (
	ProductVersion = "0.5.0-alpha.1"
	BuildID        = "dev"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "gui" {
		os.Exit(runDesktop(os.Args[2:]))
	}
	if len(os.Args) > 1 && os.Args[1] == "open-log-directory" {
		if len(os.Args) != 2 {
			os.Exit(2)
		}
		release, err := startgate.AcquireRun()
		if err != nil {
			fmt.Fprintln(os.Stderr, "安装维护期间无法打开日志目录。")
			os.Exit(1)
		}
		err = logdirectory.Open()
		release()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if code, handled := runWindowsService(os.Args[1:]); handled {
		os.Exit(code)
	}
	os.Exit(daemon.Run(ProductVersion, BuildID))
}
