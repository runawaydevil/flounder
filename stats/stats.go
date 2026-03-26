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
	pages  map[string][]Graph
}

type Graph struct {
	Title string
	SVG   string
}

func New(rrdPath string) *Stats {
	return &Stats{
		rrdPath:  rrdPath,
		interval: 15 * time.Minute,
		pages:    map[string][]Graph{},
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

// Graphs returns the current cached graphs for a given period.
func (s *Stats) Graphs(period string) []Graph {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.pages[period]
}

type routeDef struct {
	ds, label, color string
}

var routes = []routeDef{
	{"root", "/", "4CAF50"},
	{"about", "/about", "2196F3"},
	{"allusers", "/allusers", "FF9800"},
	{"login", "/login", "9C27B0"},
	{"register", "/register", "00BCD4"},
	{"search", "/search", "795548"},
	{"unknown", "unknown", "9E9E9E"},
	{"subdomain", "subdomain", "E91E63"},
}

// latRoutes is the subset shown on latency graphs (skip register/unknown)
var latRoutes = []routeDef{
	{"root", "/", "4CAF50"},
	{"about", "/about", "2196F3"},
	{"allusers", "/allusers", "FF9800"},
	{"login", "/login", "9C27B0"},
	{"search", "/search", "00BCD4"},
	{"subdomain", "subdomain", "E91E63"},
}

func (s *Stats) generatePeriod(label string, start, end time.Time) []Graph {
	var graphs []Graph

	// Total request rate
	if svg := s.graph("Request Rate ("+label+")", 800, 200, start, end, func(g *rrd.Grapher) {
		g.Def("cnt", s.rrdPath, "total_cnt", "AVERAGE")
		g.Def("cerr", s.rrdPath, "total_cerr", "AVERAGE")
		g.Def("serr", s.rrdPath, "total_serr", "AVERAGE")
		g.Area("cnt", "4CAF50", "Total Requests")
		g.Line(1.5, "cerr", "FF9800", "Client Errors (4xx)")
		g.Line(1.5, "serr", "F44336", "Server Errors (5xx)")
		g.SetVLabel("req/s")
	}); svg != "" {
		graphs = append(graphs, Graph{"Request Rate (" + label + ")", svg})
	}

	// Response latency
	if svg := s.graph("Response Latency ("+label+")", 800, 200, start, end, func(g *rrd.Grapher) {
		g.Def("lat", s.rrdPath, "total_lat", "AVERAGE")
		g.Def("mlat", s.rrdPath, "total_mlat", "AVERAGE")
		g.Area("mlat", "FFCDD2", "Max Latency")
		g.Line(1.5, "lat", "2196F3", "Avg Latency")
		g.SetVLabel("ms")
	}); svg != "" {
		graphs = append(graphs, Graph{"Response Latency (" + label + ")", svg})
	}

	// Requests by route
	if svg := s.graph("Requests by Route ("+label+")", 800, 250, start, end, func(g *rrd.Grapher) {
		g.SetVLabel("req/s")
		for i, rt := range routes {
			g.Def(rt.ds+"_cnt", s.rrdPath, rt.ds+"_cnt", "AVERAGE")
			if i == 0 {
				g.Area(rt.ds+"_cnt", rt.color, rt.label)
			} else {
				g.Area(rt.ds+"_cnt", rt.color, rt.label, "STACK")
			}
		}
	}); svg != "" {
		graphs = append(graphs, Graph{"Requests by Route (" + label + ")", svg})
	}

	// Latency by route (avg as solid lines, max as dashed lines)
	if svg := s.graph("Latency by Route ("+label+")", 800, 250, start, end, func(g *rrd.Grapher) {
		g.SetVLabel("ms")
		// Max latency as light areas behind avg lines
		for _, rt := range latRoutes {
			g.Def(rt.ds+"_mlat", s.rrdPath, rt.ds+"_mlat", "AVERAGE")
			g.Area(rt.ds+"_mlat", rt.color+"40", "") // translucent fill, no legend
		}
		// Avg latency as solid lines on top
		for _, rt := range latRoutes {
			g.Def(rt.ds+"_lat", s.rrdPath, rt.ds+"_lat", "AVERAGE")
			g.Line(1.5, rt.ds+"_lat", rt.color, rt.label)
		}
	}); svg != "" {
		graphs = append(graphs, Graph{"Latency by Route (" + label + ")", svg})
	}

	return graphs
}

func (s *Stats) generate() {
	now := time.Now()
	day := now.Add(-24 * time.Hour)
	week := now.Add(-7 * 24 * time.Hour)

	pages := map[string][]Graph{
		"24h": s.generatePeriod("24h", day, now),
		"7d":  s.generatePeriod("7d", week, now),
	}

	s.mu.Lock()
	s.pages = pages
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
