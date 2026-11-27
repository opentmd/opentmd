package updater

import "runtime"

// isWindows is a variable so tests can exercise the Windows code paths
// (bare .exe assets, ".exe" suffix) on any host.
var isWindows = func() bool { return runtime.GOOS == "windows" }
