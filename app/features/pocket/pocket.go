// Package pocket is the pocket feature: the phone's page, one column of what waits for the user, the one page the
// tailnet entry serves.
package pocket

import "patrol/sdk"

// Name is the pocket feature; PagePocket its page.
const (
	Name       = "pocket"
	PagePocket = "pocket"
)

const featureRemote = "remote"

// Row is the feature's built-in row.
func Row() sdk.Entry {
	const order = 107

	return sdk.Entry{
		Order:  order,
		What:   "The phone's page: what waits for the user, in one column",
		Icon:   sdk.IconSmartphone,
		Parent: featureRemote,
		Needs:  []string{featureRemote},
		Pages:  []string{PagePocket},
	}
}

// Declaration is the module: the row alone.
func Declaration() sdk.Module { return sdk.Module{Name: Name, Feature: Row()} }
