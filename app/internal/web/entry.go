package web

import (
	"cmp"
	"context"
	"fmt"
	"html"
	"maps"

	"patrol/internal/features"
	"patrol/internal/remote"
)

const (
	routesKey = "routes"
	tokenKey  = "token"
)

type entryKey struct{}

func withEntry(ctx context.Context, e features.EntryPoint) context.Context {
	return context.WithValue(ctx, entryKey{}, e)
}

// entryPointOf is the entry point the request came in on; loopback when none is set.
func entryPointOf(ctx context.Context) features.EntryPoint {
	if e, ok := ctx.Value(entryKey{}).(features.EntryPoint); ok {
		return e
	}

	return features.EntryLoopback
}

type transportKey struct{}

func withTransport(ctx context.Context, t remote.TransportName) context.Context {
	return context.WithValue(ctx, transportKey{}, t)
}

// transportOf is the transport a request of a phone came by; the zero one when it is not registered.
func (s *Server) transportOf(ctx context.Context) transport {
	name, _ := ctx.Value(transportKey{}).(remote.TransportName)

	return s.tail.via(name)
}

// pairedPhone says the request is a paired device on the tailnet entry, whatever its transport.
func pairedPhone(ctx context.Context) bool {
	_, paired := deviceIn(ctx)

	return entryPointOf(ctx) == features.EntryTailnet && paired
}

// streamView is what a stream sends of each snapshot: a paired phone's and the read-only view's get no desktop page token.
func (s *Server) streamView(ctx context.Context) func(boardKeys) boardKeys {
	if !pairedPhone(ctx) && entryPointOf(ctx) != entryView {
		return func(w boardKeys) boardKeys { return w }
	}

	return func(w boardKeys) boardKeys {
		// The map is shared with the other streams.
		out := maps.Clone(w)
		delete(out, tokenKey)

		return out
	}
}

type deviceKey struct{}

func withDevice(ctx context.Context, d *remote.Device) context.Context {
	return context.WithValue(ctx, deviceKey{}, d)
}

// deviceIn is the paired device the request came from.
func deviceIn(ctx context.Context) (*remote.Device, bool) {
	d, ok := ctx.Value(deviceKey{}).(*remote.Device)

	return d, ok && d != nil
}

// entryMeta is the head tags that tell the page its entry and transport and, for a paired device, the transport's page
// token it posts with, the login or else the name it is paired as, the state of its passkey, its open window and its
// notifications.
func (s *Server) entryMeta(ctx context.Context) string {
	point := entryPointOf(ctx)
	if point == entryView {
		return `<meta name="patrol-entry" content="view">`
	}

	if point != features.EntryTailnet {
		return ""
	}

	via := s.transportOf(ctx)
	meta := `<meta name="patrol-entry" content="tailnet"><meta name="patrol-transport" content="` + html.EscapeString(string(via.Name)) + `">`

	if dev, ok := deviceIn(ctx); ok && via.token != "" {
		meta += `<meta name="patrol-token" content="` + via.token + `">` +
			`<meta name="patrol-login" content="` + html.EscapeString(cmp.Or(dev.Login, dev.Name)) + `">` + passkeyMeta(dev) +
			s.confirmMeta(dev, via.Name) + s.pushMeta(ctx, dev, via.Name)
	}

	return meta
}

// pushMeta is the head tags of a phone on serve with the key it subscribes to push with, so its tap awaits no fetch, and
// whether it is subscribed.
func (s *Server) pushMeta(ctx context.Context, dev *remote.Device, t remote.TransportName) string {
	if t != remote.TransportServe {
		return ""
	}

	key, subscribed, err := s.tail.devices.PushState(ctx, dev.ID)
	if err != nil {
		if !canceled(ctx, err) {
			fmt.Fprintln(s.log, "web: push:", err)
		}

		return ""
	}

	if key == "" {
		return ""
	}

	state := stateOff
	if subscribed {
		state = metaOn
	}

	return `<meta name="patrol-push-key" content="` + key + `"><meta name="patrol-push" content="` + state + `">`
}
