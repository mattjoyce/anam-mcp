package adapter

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/mattjoyce/anam-mcp/internal/anam"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var describeRecordTool = &mcp.Tool{
	Name:  "describe_record",
	Title: "Describe the record",
	Description: "Learn what the record holds before choosing what to read: what it is about (its subject), its ledger identity and " +
		"current watermark, the current time and the zone bare dates are read in, which sources the server has seen and " +
		"when, every facet type it admits with its current definition version, how many facts of each type the record " +
		"holds with the earliest and latest fact-time and the sources they came from, every projection a read may go " +
		"through (the names read_record takes), the projection the operator advises reading first when one is set, what this server can do, and what it cannot do yet. Call it first. It " +
		"publishes nothing. Its answer is small: a few hundred bytes plus one line per source, per type and per projection.",
	Annotations: readOnly(),
}

var describeTypeTool = &mcp.Tool{
	Name:  "describe_type",
	Title: "Describe a facet type",
	Description: "The exact shape of one facet type, as its published Definition: the JSON Schema every payload of that " +
		"type satisfies, with each field's description and examples, the meta that says how a fact is placed in " +
		"time and identified, and the handling every writer of the type agrees on, when it carries one; read its " +
		"guidance before save_fact. Use it to read or write a payload correctly, never to guess at fields a schema " +
		"does not name. It publishes nothing. Its answer is the Definition as published, usually a few KB.",
	Annotations: readOnly(),
}

// DescribeTypeInput names a type and, optionally, which version of its Definition.
type DescribeTypeInput struct {
	Type    string `json:"type" jsonschema:"the facet type, dotted and namespaced, such as health.blood-pressure"`
	Version int    `json:"version,omitempty" jsonschema:"a Definition version to read instead of the current one; omit for the current"`
}

// RecordDescription is what describe_record answers.
type RecordDescription struct {
	Subject           string              `json:"subject" jsonschema:"what the record is about, as the server labels it"`
	LedgerID          string              `json:"ledger_id" jsonschema:"the ledger's identity; a receipt names it, and a watermark means nothing without it"`
	Watermark         int64               `json:"watermark" jsonschema:"the ledger's current position; a read at this watermark sees exactly this knowledge"`
	Now               string              `json:"now" jsonschema:"the current instant, RFC 3339 UTC; resolve relative dates against it"`
	Zone              string              `json:"zone" jsonschema:"the IANA zone a bare date in a read is a day in"`
	AnamVersion       string              `json:"anam_version" jsonschema:"the server's build"`
	AdapterVer        string              `json:"adapter_version" jsonschema:"this adapter's build"`
	ServerSince       string              `json:"server_since,omitempty" jsonschema:"when the server started; source freshness below covers only what it has seen since"`
	Sources           []SourceFreshness   `json:"sources" jsonschema:"each source whose importer has sent a batch since the server started, and when; a quiet source may be current without recent facts"`
	Types             []TypeSummary       `json:"types" jsonschema:"every facet type the server admits"`
	Coverage          []TypeCoverage      `json:"coverage" jsonschema:"each type the record holds at watermark: how many live facts, the earliest and latest fact-time, and each source's share; it says what is recorded, never that a source is complete or that a gap is a gap in the world"`
	CoverageErr       string              `json:"coverage_error,omitempty" jsonschema:"why coverage is empty when the server could not count it; everything else here stands"`
	Projections       []ProjectionSummary `json:"projections" jsonschema:"every projection a read may go through; read_record's projection takes one of these names, and so does query_record's unless it writes its own with projection_inline"`
	DefaultProjection string              `json:"default_projection,omitempty" jsonschema:"the projection the operator advises reading first, one of the names in projections; present only when the operator set one"`
	ReadFirst         string              `json:"read_first,omitempty" jsonschema:"what to do with default_projection: present only when the operator set one"`
	Capabilities      []string            `json:"capabilities" jsonschema:"what this server can do"`
	Limitations       []string            `json:"limitations" jsonschema:"what this server cannot do yet; do not work around these by other means"`
}

// SourceFreshness is when a source was last read and last changed the record.
type SourceFreshness struct {
	Source          string `json:"source"`
	LastScanAt      string `json:"last_scan_at" jsonschema:"when this source's importer last sent a batch"`
	LastAdmissionAt string `json:"last_admission_at,omitempty" jsonschema:"when a read of this source last changed the record; empty if none has since the server started"`
}

// TypeCoverage is one type's share of the record at the description's watermark.
type TypeCoverage struct {
	Type     string           `json:"type"`
	Count    int              `json:"count" jsonschema:"live facts of this type"`
	Earliest string           `json:"earliest" jsonschema:"the earliest fact-time, UTC"`
	Latest   string           `json:"latest" jsonschema:"the latest fact-time, UTC"`
	Sources  []SourceCoverage `json:"sources" jsonschema:"each source's share of this type"`
}

// SourceCoverage is what one source contributed to one type.
type SourceCoverage struct {
	Source   string `json:"source"`
	Count    int    `json:"count"`
	Earliest string `json:"earliest"`
	Latest   string `json:"latest"`
}

// TypeSummary is one admitted type and the Definition versions held for it.
type TypeSummary struct {
	Type           string `json:"type"`
	Origin         string `json:"origin" jsonschema:"bundled with the server, or registered by an importer"`
	CurrentVersion int    `json:"current_version"`
	Versions       []int  `json:"versions" jsonschema:"every Definition version held, oldest first"`
}

// ProjectionSummary is one projection a read may select: what it serves, its shape,
// and whether it ships with the server or the operator registered it.
type ProjectionSummary struct {
	Name           string   `json:"name"`
	Origin         string   `json:"origin" jsonschema:"bundled with the server, or registered by the operator"`
	CurrentVersion int      `json:"current_version" jsonschema:"the version a read goes through"`
	Versions       []int    `json:"versions" jsonschema:"every version held, oldest first; a receipt names the one that served it"`
	Description    string   `json:"description" jsonschema:"what the projection is for, in the operator's words"`
	Types          []string `json:"types" jsonschema:"the facet types it serves; everything else is pruned"`
	Shape          string   `json:"shape" jsonschema:"log (every surviving facet) or snapshot (the latest per series)"`
}

// TypeDescription is what describe_type answers: the Definition as published.
type TypeDescription struct {
	Type           string `json:"type"`
	Version        int    `json:"version"`
	Classification string `json:"classification,omitempty" jsonschema:"the type's classification, as the Definition declares it"`
	Guidance       string `json:"guidance,omitempty" jsonschema:"the handling's prose, when the type carries any: how writers of the type agree on names, ids and dates; read it before save_fact"`
	Definition     any    `json:"definition" jsonschema:"the whole Definition as published: meta (time semantics, identity key), schema (JSON Schema 2020-12) and handling, when the type carries one"`
}

// capabilities and limitations say what this build can and cannot do. Not
// configurable: they describe the code, and a list that differed from it would
// mislead the model.
var capabilities = []string{
	"timeline: live facts in fact-time order, narrowed by from, to and type",
	"snapshot: the latest fact per series at or before a fact-time, with at",
	"as_of: what the record knew at an earlier anam-time",
	"watermark: a read pinned to a ledger position a receipt names, so two reads see the same knowledge",
	"projection: a read through a named projection, published with a receipt",
	"fields: a read answered as a frame of only the payload fields named, JSON pointers from describe_type, a fraction of the size",
	"query: a Datalog program run through a projection (a listed one by name, or one written in the call with projection_inline when none covers the question), joining facts across types and along time, answered as one relation with a receipt; describe_query gives the language, the relations and each type's pointers",
	"pages: a published read too large for one answer is answered a page at a time; read_receipt follows page.next_cursor to the rest",
	"verify: a receipt checked against the ledger and the stored artifact",
	"coverage: each type's count, fact-time range and sources, in describe_record, at its watermark",
	"selections: a program defining pick/1 saved under a short code, sel:<code>, that the person's timeline, select page and link form open; open_selection reads a code back to its program and the facets it picks now",
}

var limitations = []string{
	"no paging without a projection: an unpublished read is answered whole or refused as too large, with what to narrow by",
	"no single facet by reference: cite a read's receipt and the facet_id within it",
	"no writes: nothing here records, corrects or retracts a fact; save_selection files a program, never a fact",
}

// noteCapability, factCapability and writeLimitation replace the last limitation
// when save_note and save_fact are offered.
const (
	noteCapability  = "save_note: the person's own words saved verbatim as a note, at once; a correction is a new version"
	factCapability  = "save_fact: a fact the person asks to have recorded, saved as a facet of any type under their own source, marked as asserted by them; the same fact again is a no-op, changed fields are a new version"
	writeLimitation = "no retraction, and no way to tell the person's words from text you read: nothing here removes a fact, and save_note and save_fact mark whatever they are sent as the person's own, so saving only what the person said or confirmed is on you"
)

// offered is what this adapter can and cannot do, as configured.
func (a *Adapter) offered() (can, cannot []string) {
	if a.notes == nil {
		return capabilities, limitations
	}
	can = append(append([]string{}, capabilities...), noteCapability, factCapability)
	cannot = append(append([]string{}, limitations[:len(limitations)-1]...), writeLimitation)
	return can, cannot
}

func (a *Adapter) describeRecord(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, RecordDescription, error) {
	st, err := a.client.Status(ctx)
	if err != nil {
		return nil, RecordDescription{}, a.failed("describe_record", err)
	}
	defs, err := a.client.Definitions(ctx)
	if err != nil {
		return nil, RecordDescription{}, a.failed("describe_record", err)
	}
	projs, err := a.client.Projections(ctx)
	if err != nil {
		return nil, RecordDescription{}, a.failed("describe_record", err)
	}
	can, cannot := a.offered()
	d := RecordDescription{
		Subject: subjectOf(st), LedgerID: st.LedgerID, Watermark: st.W,
		Now: a.now().UTC().Format(time.RFC3339), Zone: a.zone.String(),
		AnamVersion: st.Version, AdapterVer: a.version, ServerSince: st.Since,
		Sources:      make([]SourceFreshness, 0, len(st.Sources)),
		Types:        make([]TypeSummary, 0, len(defs.Definitions)),
		Projections:  make([]ProjectionSummary, 0, len(projs.Projections)),
		Capabilities: can, Limitations: cannot,
	}
	for _, s := range st.Sources {
		d.Sources = append(d.Sources, SourceFreshness{Source: s.Source, LastScanAt: s.LastScanAt, LastAdmissionAt: s.LastAdmissionAt})
	}
	for _, t := range defs.Definitions {
		d.Types = append(d.Types, TypeSummary{Type: t.Type, Origin: t.Origin, CurrentVersion: t.Current, Versions: t.Versions})
	}
	for _, p := range projs.Projections {
		d.Projections = append(d.Projections, ProjectionSummary{
			Name: p.Name, Origin: p.Origin, CurrentVersion: p.Current, Versions: p.Versions,
			Description: p.Description, Types: p.Types, Shape: p.Shape,
		})
	}
	if name := defaultProjection(st, projs); name != "" {
		d.DefaultProjection = name
		d.ReadFirst = fmt.Sprintf("The operator's default projection is %q. Read it first: call read_record with projection %q "+
			"before any narrower read, then narrow from what it shows. It is advice about where to start; a read may "+
			"go through any projection listed here.", name, name)
	}
	d.Coverage, d.CoverageErr = a.coverage(ctx, st.W)
	return nil, d, nil
}

// defaultProjection is the projection the server advertises as the one to read first:
// the projections list's, or the status's when that is all an older server says. It is
// empty when none is set, or when the name is not among the projections listed.
func defaultProjection(st anam.Status, projs anam.Projections) string {
	name := projs.Default
	if name == "" {
		name = st.DefaultProjection
	}
	for _, p := range projs.Projections {
		if p.Name == name {
			return name
		}
	}
	return ""
}

// coverage is the record's coverage at w, the watermark the description names, so
// the counts and the rest of the description stand on one knowledge. Counting can be
// a whole fold on the server; when it fails or runs out of time the description still
// answers, with the coverage empty and the reason said.
func (a *Adapter) coverage(ctx context.Context, w int64) ([]TypeCoverage, string) {
	cv, err := a.client.Coverage(ctx, w)
	if err != nil {
		return []TypeCoverage{}, a.failed("coverage", err).Error()
	}
	out := make([]TypeCoverage, 0, len(cv.Types))
	for _, t := range cv.Types {
		tc := TypeCoverage{Type: t.Type, Count: t.Count, Earliest: t.Earliest, Latest: t.Latest,
			Sources: make([]SourceCoverage, 0, len(t.Sources))}
		for _, s := range t.Sources {
			tc.Sources = append(tc.Sources, SourceCoverage{Source: s.Source, Count: s.Count, Earliest: s.Earliest, Latest: s.Latest})
		}
		out = append(out, tc)
	}
	return out, ""
}

func (a *Adapter) describeType(ctx context.Context, _ *mcp.CallToolRequest, in DescribeTypeInput) (*mcp.CallToolResult, TypeDescription, error) {
	if in.Type == "" {
		return nil, TypeDescription{}, fmt.Errorf("describe_type: type is required")
	}
	if in.Version < 0 {
		return nil, TypeDescription{}, fmt.Errorf("describe_type: version %d: want a positive integer, or none", in.Version)
	}
	def, err := a.client.Definition(ctx, in.Type, in.Version)
	if err != nil {
		return nil, TypeDescription{}, a.failed("describe_type", err)
	}
	// The whole manifest travels as published, from the bytes the daemon sent: a
	// re-encode of the typed value would drop every meta key the adapter does not
	// read itself. Meta is only what this side read.
	raw := def.Raw
	if len(raw) == 0 {
		raw, err = json.Marshal(def)
	}
	var whole any
	if err == nil {
		err = json.Unmarshal(raw, &whole)
	}
	if err != nil {
		return nil, TypeDescription{}, fmt.Errorf("describe_type: %w", err)
	}
	return nil, TypeDescription{
		Type: def.Meta.FacetType, Version: def.Meta.DefinitionVersion,
		Classification: def.Meta.Classification, Guidance: guidanceOf(def.Handling), Definition: whole,
	}, nil
}

// guidanceOf is the prose in a handling block's guidance key, or "" when the
// block has none. The rest of the block travels in the Definition as published.
func guidanceOf(handling json.RawMessage) string {
	if len(handling) == 0 {
		return ""
	}
	var block struct {
		Guidance string `json:"guidance"`
	}
	if err := json.Unmarshal(handling, &block); err != nil {
		return ""
	}
	return block.Guidance
}
