package main

import (
	"fmt"
	"os"
	"syscall"
)

func main() {
	var rl syscall.Rlimit
	if syscall.Getrlimit(syscall.RLIMIT_NOFILE, &rl) == nil {
		rl.Cur = rl.Max
		_ = syscall.Setrlimit(syscall.RLIMIT_NOFILE, &rl)
	}
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: openlibrary-prepare census|extract|prepare [flags]")
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "census":
		err = runCensus(os.Args[2:])
	case "extract":
		err = runExtract(os.Args[2:])
	case "prepare":
		err = runPrepare(os.Args[2:])
	case "diff":
		err = runDiff(os.Args[2:])
	case "apply":
		err = runApply(os.Args[2:])
	case "search-refresh":
		err = runSearchRefresh(os.Args[2:])
	case "verify":
		err = runVerify(os.Args[2:])
	case "sourcecheck":
		err = runSourceCheck(os.Args[2:])
	case "linkcheck":
		err = runLinkCheck(os.Args[2:])
	default:
		err = fmt.Errorf("unknown command %q", os.Args[1])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}
