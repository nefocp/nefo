package main

import (
	"fmt"
	"os"
	"strconv"

	"github.com/nefocp/nefo/internal/bindfilter"
)

// cmdBindfilter is not in the help (internal/bindfilter):
//
//	bindfilter attach [port…]  a unit's ExecStartPre: attach the filter that
//	                           keeps website code off other programs' ports
//	                           to the unit's control group
//	bindfilter attach-slice    the same for the slice the unit runs in
//	                           (cron jobs every few seconds)
//	bindfilter exec <program>  attach the filter to the caller's scope, then
//	                           run the program (the panel's commands run as
//	                           a website's user)
//	bindfilter probe [attach]  the panel's test of whether the filter works
func cmdBindfilter(args []string) error {
	usage := fmt.Errorf("usage: nefo bindfilter attach [port…] | attach-slice | exec <program> [args] | probe [attach]")
	if len(args) == 0 {
		return usage
	}
	switch args[0] {
	case "attach":
		var ports []int
		for _, a := range args[1:] {
			p, err := strconv.Atoi(a)
			if err != nil || p < 1 || p > 65535 {
				return fmt.Errorf("invalid port %q", a)
			}
			ports = append(ports, p)
		}
		return bindfilter.AttachSelf(ports)
	case "attach-slice":
		return bindfilter.AttachParent()
	case "exec":
		return bindfilter.ExecMain(args[1:])
	case "probe":
		os.Exit(bindfilter.ProbeMain(len(args) == 2 && args[1] == "attach"))
	}
	return usage
}
