package main

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/daemon"
)

// warpCmd brings a session forward in herdr on this computer, to go on
// with what was done on the phone (docs/architecture.md §8.6). Without a
// session it lists the ones used from other devices lately.
func warpCmd(args []string) error {
	if len(args) > 0 && strings.HasPrefix(args[0], "-") {
		return errors.New("usage: bonfire warp [number | session | words of its title]")
	}
	home, err := daemon.Home()
	if err != nil {
		return err
	}
	resp, err := daemon.Warp(daemon.SocketPath(home), strings.Join(args, " "))
	if err != nil {
		return err
	}
	switch {
	case resp.Focused != nil:
		fmt.Printf("herdr shows %s (%s)\n", resp.Focused.Title, resp.Focused.Pane)
		return nil
	case resp.Error != "":
		printWarpList(resp.Sessions, false)
		return errors.New(resp.Error)
	case len(resp.Sessions) == 0:
		fmt.Println("no session was used from another device lately; name one: bonfire warp <words of its title>")
		return nil
	}
	printWarpList(resp.Sessions, true)
	fmt.Println("bonfire warp <number> brings one forward")
	return nil
}

func printWarpList(ss []daemon.WarpSession, numbered bool) {
	now := time.Now()
	for i, s := range ss {
		where := s.Pane
		if s.Workspace != "" {
			where = s.Workspace + " " + s.Pane
		}
		lead := "  "
		if numbered {
			lead = fmt.Sprintf("%d ", i+1)
		}
		when := ""
		if s.RemoteAtMs > 0 {
			when = "  " + agoText(now.Sub(time.UnixMilli(s.RemoteAtMs)))
		}
		fmt.Printf("%s %s  [%s]%s\n", lead, s.Title, where, when)
	}
}

func agoText(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%d min ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d h ago", int(d.Hours()))
	}
	return fmt.Sprintf("%d days ago", int(d.Hours()/24))
}
