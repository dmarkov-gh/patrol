// Package icon is the lucide icon names a feature may draw.
package icon

import (
	"errors"
	"fmt"
	"slices"
)

// Icon is a lucide icon name in PascalCase; the page draws these and no other.
type Icon string

const (
	IconActivity          Icon = "Activity"
	IconBoxes             Icon = "Boxes"
	IconBug               Icon = "Bug"
	IconCompass           Icon = "Compass"
	IconContainer         Icon = "Container"
	IconCPU               Icon = "Cpu"
	IconDatabase          Icon = "Database"
	IconFileDiff          Icon = "FileDiff"
	IconFileText          Icon = "FileText"
	IconFolderGit2        Icon = "FolderGit2"
	IconGauge             Icon = "Gauge"
	IconGitMerge          Icon = "GitMerge"
	IconHardHat           Icon = "HardHat"
	IconKeyRound          Icon = "KeyRound"
	IconLaptop            Icon = "Laptop"
	IconLayoutDashboard   Icon = "LayoutDashboard"
	IconMessageSquareText Icon = "MessageSquareText"
	IconNetwork           Icon = "Network"
	IconPackage           Icon = "Package"
	IconPanelsTopLeft     Icon = "PanelsTopLeft"
	IconPin               Icon = "Pin"
	IconPuzzle            Icon = "Puzzle"
	IconRocket            Icon = "Rocket"
	IconScanEye           Icon = "ScanEye"
	IconScrollText        Icon = "ScrollText"
	IconSend              Icon = "Send"
	IconShieldCheck       Icon = "ShieldCheck"
	IconShip              Icon = "Ship"
	IconSmartphone        Icon = "Smartphone"
	IconSparkles          Icon = "Sparkles"
	IconTerminal          Icon = "Terminal"
	IconTicket            Icon = "Ticket"
	IconUsers             Icon = "Users"
	IconWifi              Icon = "Wifi"
)

// All lists every icon.
//
//nolint:gochecknoglobals // a fixed list
var All = []Icon{
	IconActivity, IconBoxes, IconBug, IconCompass, IconContainer, IconCPU, IconDatabase, IconFileDiff, IconFileText, IconFolderGit2,
	IconGauge, IconGitMerge, IconHardHat, IconKeyRound, IconLaptop, IconLayoutDashboard, IconMessageSquareText, IconNetwork,
	IconPackage, IconPanelsTopLeft, IconPin, IconPuzzle, IconRocket, IconScanEye, IconScrollText, IconSend,
	IconShieldCheck, IconShip, IconSmartphone, IconSparkles, IconTerminal, IconTicket, IconUsers, IconWifi,
}

// ErrIcon is an icon name outside All.
var ErrIcon = errors.New("feature icon")

// UnmarshalText accepts the empty name and every name in All.
func (i *Icon) UnmarshalText(b []byte) error {
	v := Icon(b)
	if v != "" && !slices.Contains(All, v) {
		return fmt.Errorf("%w: unknown icon %q", ErrIcon, b)
	}

	*i = v

	return nil
}
