package web

import (
	"cmp"
	"context"
	"encoding/json"
	"html"
	"net/http"
	"slices"
	"strings"

	"patrol/internal/features"
	"patrol/internal/remote"
)

const (
	// pocketRoute is the one route a stream on the tailnet entry reads.
	pocketRoute = "pocket"
	routesKey   = "routes"
	outcomesKey = "outcomes"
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

// entryRoutes forces the pocket route on the tailnet entry, whatever the request asked.
func entryRoutes(ctx context.Context, routes []string) []string {
	if entryPointOf(ctx) == features.EntryTailnet {
		return []string{pocketRoute}
	}

	return routes
}

type eventSender func(ctx context.Context, w http.ResponseWriter, fl http.Flusher, seq, head int64) (int64, bool)

// streamView is what a stream on routes sends of each snapshot and of the journal: a pocket stream gets pocketWire and
// no event, which carries every payload.
func (s *Server) streamView(routes []string) (func(boardKeys) boardKeys, eventSender) {
	if !slices.Equal(routes, []string{pocketRoute}) {
		return func(w boardKeys) boardKeys { return w }, s.sendEvents
	}

	memo := map[string]pocketValue{}

	return func(w boardKeys) boardKeys { return pocketWire(s.boardSections(), s.hub.commands, w, memo) },
		func(_ context.Context, _ http.ResponseWriter, _ http.Flusher, seq, _ int64) (int64, bool) {
			return seq, true
		}
}

// pocketWire is what a pocket stream gets of wire: the keys whose sections name pocket, an `*` alone not counting, with
// the leaders' card keys following `leaders`, each value through narrowWire, `routes` saying pocket and `outcomes` cut
// to the tailnet's commands.
func pocketWire(sections []features.BoardSection, commands map[string]features.Command, wire boardKeys,
	memo map[string]pocketValue) boardKeys {
	named := map[string]bool{}

	for i := range sections {
		if slices.Contains(sections[i].Routes, pocketRoute) {
			named[sections[i].Key] = true
		}
	}

	out := boardKeys{}

	for k, v := range wire {
		if named[k] || named[leadersKey] && strings.HasPrefix(k, leadersKey+"/") {
			out[k] = v
		}
	}

	out = narrowWire(out, memo)

	if raw, ok := out[outcomesKey]; ok {
		delete(out, outcomesKey)

		if cut := pocketOutcomes(raw, commands); cut != nil {
			out[outcomesKey] = cut
		}
	}

	if len(out) > 0 && named[routesKey] {
		out[routesKey] = []byte(`["` + pocketRoute + `"]`)
	}

	return out
}

// pocketOutcomes are the outcomes in raw of the commands the tailnet entry serves; nil when raw is no list of them.
func pocketOutcomes(raw json.RawMessage, commands map[string]features.Command) json.RawMessage {
	var list []json.RawMessage
	if json.Unmarshal(raw, &list) != nil {
		return nil
	}

	kept := []json.RawMessage{}

	for _, o := range list {
		var of struct {
			Cmd string `json:"cmd"`
		}
		if json.Unmarshal(o, &of) != nil {
			return nil
		}

		if commands[of.Cmd].Entries.Serves(features.EntryTailnet) {
			kept = append(kept, o)
		}
	}

	cut, err := json.Marshal(kept)
	if err != nil {
		return nil
	}

	return cut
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
// token it posts with, the login or else the name it is paired as, the state of its passkey and its open window.
func (s *Server) entryMeta(ctx context.Context) string {
	if entryPointOf(ctx) != features.EntryTailnet {
		return ""
	}

	via := s.transportOf(ctx)
	meta := `<meta name="patrol-entry" content="tailnet"><meta name="patrol-transport" content="` + html.EscapeString(string(via.Name)) + `">`

	if dev, ok := deviceIn(ctx); ok && via.token != "" {
		meta += `<meta name="patrol-token" content="` + via.token + `">` +
			`<meta name="patrol-login" content="` + html.EscapeString(cmp.Or(dev.Login, dev.Name)) + `">` + passkeyMeta(dev) +
			s.confirmMeta(dev, via.Name)
	}

	return meta
}
