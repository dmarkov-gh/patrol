package web

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"

	"patrol/internal/features"
)

// streamRoutes is the page routes a stream reads; none named means every key.
func streamRoutes(r *http.Request) []string {
	var routes []string

	for _, route := range r.URL.Query()["route"] {
		if route != "" && len(route) <= maxRoute && len(routes) < maxRoutes && !slices.Contains(routes, route) {
			routes = append(routes, route)
		}
	}

	return routesOrAll(routes)
}

func routesOrAll(routes []string) []string {
	if len(routes) == 0 {
		return []string{features.AllRoutes}
	}

	return routes
}

// routeView is what one stream's routes read of a snapshot; a nil reads is every key.
type routeView struct {
	reads  map[string]bool // by section key
	routes json.RawMessage
	suffix string
}

func (s *Server) routeView(routes []string) routeView {
	own := slices.Sorted(slices.Values(routes))
	sections := s.boardSections()

	if !allNamed(sections, own) {
		return routeView{}
	}

	raw, err := encode(own)
	if err != nil {
		return routeView{}
	}

	read := map[string]bool{}

	for i := range sections {
		sec := &sections[i]
		read[sec.Key] = read[sec.Key] || slices.Contains(sec.Routes, features.AllRoutes) ||
			slices.ContainsFunc(sec.Routes, func(route string) bool { return slices.Contains(own, route) })
	}

	return routeView{reads: read, routes: raw, suffix: ":" + strings.Join(own, ",")}
}

// narrow is wire without the keys the routes do not read, naming those routes; wire is shared, so never written.
func (v routeView) narrow(wire boardKeys) boardKeys {
	if v.reads == nil {
		return wire
	}

	out := make(boardKeys, len(wire))

	for k, raw := range wire {
		// An element key (areas/NAME) goes with its section.
		section, _, _ := strings.Cut(k, "/")
		if read, known := v.reads[section]; read || !known {
			out[k] = raw
		}
	}

	if _, ok := out[routesKey]; ok {
		out[routesKey] = v.routes
	}

	return out
}

// name is the id of the narrowed snapshot id: streams of different routes hold different keys.
func (v routeView) name(id string) string { return id + v.suffix }
