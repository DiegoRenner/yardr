package pack

import "yardr.dev/yardr/internal/store"

// Noun names what a pack is for a person: "connector" for kind source,
// "frame" for a frame alone, else "line".
func Noun(kind string, frameOnly bool) string {
	switch {
	case kind == KindSource:
		return "connector"
	case frameOnly:
		return "frame"
	default:
		return "line"
	}
}

// Noun names what p is for a person.
func (p *Pack) Noun() string { return Noun(p.Kind, p.FrameOnly()) }

// Noun names what p's pack is for a person.
func (p *Plan) Noun() string { return Noun(p.Kind, p.frameOnly) }

// RecordNoun names what an imported pack record is for a person: a line when
// imported into a depot, a connector when imported into the yard with a
// declared source, a frame alone when it carries a frame, else a line.
func RecordNoun(rec store.PackImport) string {
	if rec.Depot != "" {
		return "line"
	}
	for _, o := range rec.Objects {
		if o.Kind == "source" {
			return "connector"
		}
	}
	if rec.Frame != "" {
		return "frame"
	}
	return "line"
}
