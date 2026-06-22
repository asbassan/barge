//go:build ignore
package main
n
import (
    "flag"
    "fmt"
    barge "github.com/Azure/brigadier/internal/build/barge"
)

cmd := flag.String(
    "cmd", 
    "help", "Available commands: help, build, run, stop, ps",
)

flag.Parse()

switch *cmd {
    case "build":
        barge.MustBuild("")

    case "run":
        barge.MustRun("")

    // ... snip ...
}
