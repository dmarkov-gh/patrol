//go:build !darwin

package proc

import "os/exec"

// UtilityArgv is argv: only darwin has QoS classes.
func UtilityArgv(argv []string) []string { return argv }

// UtilityCmd leaves cmd as it is off darwin.
func UtilityCmd(*exec.Cmd) {}
