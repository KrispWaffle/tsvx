package osutil

import "os"

// ExitWithSignal ends the program. The port has no signal handlers, so nothing calls this.
func ExitWithSignal(sig os.Signal) { os.Exit(1) }
