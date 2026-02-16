package stats

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/alexwennerberg/rrd"
)

// Stats generates and caches SVG graphs from an RRD file.
type Stats struct {
	rrdPath  string
	interval time.Duration

	mu     sync.RWMutex
	graphs []Graph
}

type Graph struct {
	Title string
	SVG   string
}

func New(rrdPath string) *Stats {
	return &Stats{
		rrdPath:  rrdPath,
		interval: 15 * time.Minute,
	}
}

// Run starts the background graph regeneration loop.
func (s *Stats) Run() {
	s.generate()
	go func() {
		ticker := time.NewTicker(s.interval)
		for range ticker.C {
			s.generate()
		}
	}()
}

// Refresh regenerates all graphs immediately.
func (s *Stats) Refresh() {
	s.generate()
}

// Graphs returns the current cached graphs.
func (s *Stats) Graphs() []Graph {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.graphs
}

func (s *Stats) generate() {
	now := time.Now()
	day := now.Add(-24 * time.Hour)
	week := now.Add(-7 * 24 * time.Hour)

	var graphs []Graph

	// Total request rate (24h)
	if svg := s.graph("Request Rate (24h)", 800, 200, day, now, func(g *rrd.Grapher) {
		g.Def("cnt", s.rrdPath, "total_cnt", "AVERAGE")
		g.Def("cerr", s.rrdPath, "total_cerr", "AVERAGE")
		g.Def("serr", s.rrdPath, "total_serr", "AVERAGE")
		g.Area("cnt", "4CAF50", "Total Requests")
		g.Line(1.5, "cerr", "FF9800", "Client Errors (4xx)")
		g.Line(1.5, "serr", "F44336", "Server Errors (5xx)")
		g.SetVLabel("req/s")
	}); svg != "" {
		graphs = append(graphs, Graph{"Request Rate (24h)", svg})
	}

	// Total request rate (7d)
	if svg := s.graph("Request Rate (7d)", 800, 200, week, now, func(g *rrd.Grapher) {
		g.Def("cnt", s.rrdPath, "total_cnt", "AVERAGE")
		g.Def("cerr", s.rrdPath, "total_cerr", "AVERAGE")
		g.Def("serr", s.rrdPath, "total_serr", "AVERAGE")
		g.Area("cnt", "4CAF50", "Total Requests")
		g.Line(1.5, "cerr", "FF9800", "Client Errors (4xx)")
		g.Line(1.5, "serr", "F44336", "Server Errors (5xx)")
		g.SetVLabel("req/s")
	}); svg != "" {
		graphs = append(graphs, Graph{"Request Rate (7d)", svg})
	}

	// Latency (24h)
	if svg := s.graph("Response Latency (24h)", 800, 200, day, now, func(g *rrd.Grapher) {
		g.Def("lat", s.rrdPath, "total_lat", "AVERAGE")
		g.Def("mlat", s.rrdPath, "total_mlat", "AVERAGE")
		g.Area("mlat", "FFCDD2", "Max Latency")
		g.Line(1.5, "lat", "2196F3", "Avg Latency")
		g.SetVLabel("ms")
	}); svg != "" {
		graphs = append(graphs, Graph{"Response Latency (24h)", svg})
	}

	// Latency (7d)
	if svg := s.graph("Response Latency (7d)", 800, 200, week, now, func(g *rrd.Grapher) {
		g.Def("lat", s.rrdPath, "total_lat", "AVERAGE")
		g.Def("mlat", s.rrdPath, "total_mlat", "AVERAGE")
		g.Area("mlat", "FFCDD2", "Max Latency")
		g.Line(1.5, "lat", "2196F3", "Avg Latency")
		g.SetVLabel("ms")
	}); svg != "" {
		graphs = append(graphs, Graph{"Response Latency (7d)", svg})
	}

	// Per-route request rate (24h)
	routes := []struct {
		ds, label, color string
	}{
		{"root_cnt", "/", "4CAF50"},
		{"about_cnt", "/about", "2196F3"},
		{"allusers_cnt", "/allusers", "FF9800"},
		{"login_cnt", "/login", "9C27B0"},
		{"register_cnt", "/register", "00BCD4"},
		{"search_cnt", "/search", "795548"},
		{"unknown_cnt", "unknown", "9E9E9E"},
	}
	if svg := s.graph("Requests by Route (24h)", 800, 250, day, now, func(g *rrd.Grapher) {
		g.SetVLabel("req/s")
		for i, rt := range routes {
			g.Def(rt.ds, s.rrdPath, rt.ds, "AVERAGE")
			if i == 0 {
				g.Area(rt.ds, rt.color, rt.label)
			} else {
				g.Area(rt.ds, rt.color, rt.label, "STACK")
			}
		}
	}); svg != "" {
		graphs = append(graphs, Graph{"Requests by Route (24h)", svg})
	}

	// Per-route latency (24h)
	latRoutes := []struct {
		ds, label, color string
	}{
		{"root_lat", "/", "4CAF50"},
		{"about_lat", "/about", "2196F3"},
		{"allusers_lat", "/allusers", "FF9800"},
		{"login_lat", "/login", "9C27B0"},
		{"search_lat", "/search", "00BCD4"},
	}
	if svg := s.graph("Latency by Route (24h)", 800, 250, day, now, func(g *rrd.Grapher) {
		g.SetVLabel("ms")
		for _, rt := range latRoutes {
			g.Def(rt.ds, s.rrdPath, rt.ds, "AVERAGE")
			g.Line(1.5, rt.ds, rt.color, rt.label)
		}
	}); svg != "" {
		graphs = append(graphs, Graph{"Latency by Route (24h)", svg})
	}

	s.mu.Lock()
	s.graphs = graphs
	s.mu.Unlock()
}

var graphCounter int

func (s *Stats) graph(title string, w, h uint, start, end time.Time, build func(*rrd.Grapher)) string {
	g := rrd.NewGrapher()
	g.SetTitle(title)
	g.SetSize(w, h)
	g.SetImageFormat("SVG")
	g.SetLowerLimit(0)
	build(g)
	_, buf, err := g.Graph(start, end)
	if err != nil {
		return ""
	}
	// Make glyph/clip IDs unique per graph so multiple inline SVGs don't collide
	graphCounter++
	prefix := fmt.Sprintf("g%d-", graphCounter)
	svg := string(buf)
	svg = strings.ReplaceAll(svg, "id=\"glyph-", "id=\""+prefix+"glyph-")
	svg = strings.ReplaceAll(svg, "#glyph-", "#"+prefix+"glyph-")
	svg = strings.ReplaceAll(svg, "id=\"clip-", "id=\""+prefix+"clip-")
	svg = strings.ReplaceAll(svg, "#clip-", "#"+prefix+"clip-")
	svg = strings.ReplaceAll(svg, "id=\"mask-", "id=\""+prefix+"mask-")
	svg = strings.ReplaceAll(svg, "#mask-", "#"+prefix+"mask-")
	svg = strings.ReplaceAll(svg, "id=\"surface", "id=\""+prefix+"surface")
	return svg
}
