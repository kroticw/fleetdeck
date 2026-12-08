//go:build darwin

package main

import (
	"fmt"
	"strings"
)

// hostScript is the user script the board gets before its page loads: the host
// object web/js/host.js reads.
//
// hostOnStand marks the host object stand: true, for a window on a CI stand
// (standSocketEnv): the board then says in the window's log what a screenshot
// alone cannot prove (web/js/standreport.js). Never set in a person's window.
var hostOnStand bool

// hostStandOpen is what a stand's board opens as it loads (standOpenEnv):
// "newcard", "session", ... comma-separated, or nothing. Read only when
// hostOnStand.
var hostStandOpen string

func hostScript(glass glassMode) string {
	var b strings.Builder
	b.WriteString("(function(){if(window.fleetdeckHost)return;")
	// nativeBoard: the board is drawn natively over the page, which keeps the
	// settings and the domain windows and leaves the bar, the band and the
	// board's stand reports to it (web/js/host.js).
	fmt.Fprintf(&b, `var host={version:1,surface:"board",glass:%q,nativeBoard:true,receive:function(){}};`, string(glass))
	if hostOnStand {
		b.WriteString("host.stand=true;")
		if hostStandOpen != "" {
			fmt.Fprintf(&b, "host.standOpen=%q;", hostStandOpen)
		}
	}
	b.WriteString("window.fleetdeckHost=host;})();")
	return b.String()
}
