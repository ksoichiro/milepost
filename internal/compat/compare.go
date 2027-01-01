package compat

import (
	"fmt"
	"maps"
	"slices"
)

// flow says who writes a JSON value and who reads it.
type flow int

const (
	// toServer is written by an older program and read by today's server,
	// which checks it: parameters, bodies, results of jobs.
	toServer flow = iota
	// answer is written by today's server and read by an older client. Our
	// clients ignore fields they do not know and read an absent one or a null
	// as the zero value.
	answer
	// payload is an answer that a runner acts on. It refuses a value of an
	// enum that it does not know.
	payload
)

type comparison struct {
	old, now *Snapshot
	prefix   string
	breaks   []string
	// seen ends the recursion of schemas that contain themselves and reports
	// a shared schema once.
	seen map[seenKey]bool
}

type seenKey struct {
	old, now string
	flow     flow
}

// Breaks compares today's definitions with the stored ones of the protocols
// that the server supports, and returns what would stop working.
func Breaks(stored map[int]*Snapshot, today *Snapshot) []string {
	var out []string
	for _, protocol := range slices.Sorted(maps.Keys(stored)) {
		if protocol >= today.Protocol-1 {
			out = append(out, compare(stored[protocol], today)...)
		}
	}
	return out
}

func compare(old, now *Snapshot) []string {
	c := &comparison{old: old, now: now, prefix: fmt.Sprintf("protocol %d: ", old.Protocol), seen: map[seenKey]bool{}}
	for _, key := range slices.Sorted(maps.Keys(old.Operations)) {
		if op := now.Operations[key]; op == nil {
			c.add(key, "the operation was removed")
		} else {
			c.operation(key, old.Operations[key], op)
		}
	}
	for _, kind := range slices.Sorted(maps.Keys(now.Jobs)) {
		c.job(kind, old.Jobs[kind], now.Jobs[kind])
	}
	return c.breaks
}

func (c *comparison) add(at, format string, args ...any) {
	c.breaks = append(c.breaks, c.prefix+at+": "+fmt.Sprintf(format, args...))
}

func (c *comparison) operation(key string, old, now *Operation) {
	for _, name := range slices.Sorted(maps.Keys(old.Parameters)) {
		at, p := key+" "+name, now.Parameters[name]
		if p == nil {
			c.add(at, "the parameter was removed")
			continue
		}
		if p.Required && !old.Parameters[name].Required {
			c.add(at, "the parameter is now required")
		}
		c.deprecated(at, p.Schema)
		c.schema(at, old.Parameters[name].Schema, p.Schema, toServer)
	}
	for _, name := range slices.Sorted(maps.Keys(now.Parameters)) {
		if old.Parameters[name] == nil && now.Parameters[name].Required {
			c.add(key+" "+name, "the new parameter is required")
		}
	}
	if now.BodyRequired && !old.BodyRequired {
		c.add(key, "the body is now required")
	}
	c.contents(key+" body", old.Body, now.Body, toServer)
	c.contents(key+" answer", old.Answer, now.Answer, answer)
}

func (c *comparison) contents(at string, old, now map[string]*Schema, f flow) {
	for _, media := range slices.Sorted(maps.Keys(old)) {
		if now[media] == nil {
			c.add(at, "%s was removed", media)
			continue
		}
		c.schema(at, old[media], now[media], f)
	}
}

// job compares a kind. One that is gone is fine: the server no longer asks for
// it.
func (c *comparison) job(kind string, old, now *Job) {
	gets := now.MinProtocol <= c.old.Protocol
	switch {
	case old == nil && gets:
		c.add(kind, "the kind is new, so its MinProtocol must be a later protocol")
	case old != nil && !gets:
		c.add(kind, "runners of this protocol no longer get the kind")
	case old != nil:
		c.part(kind+" payload", old.Payload, now.Payload, payload)
		c.part(kind+" input", old.Input, now.Input, payload)
		c.part(kind+" result", old.Result, now.Result, toServer)
		c.part(kind+" output", old.Output, now.Output, toServer)
	}
}

func (c *comparison) part(at string, old, now *Schema, f flow) {
	switch {
	case old == nil && now == nil:
	case old == nil && f == toServer:
		c.add(at, "is new, but older runners do not send it")
	case old == nil: // older runners ignore it
	case now == nil:
		c.add(at, "was removed")
	default:
		c.schema(at, old, now, f)
	}
}

// deprecated reports a mark that came without raising the protocol. Programs
// of this protocol are already in use and rely on the form, so the next
// protocol could not remove it.
func (c *comparison) deprecated(at string, now *Schema) {
	if now.Deprecated && c.old.Protocol == c.now.Protocol {
		c.add(at, "is marked deprecated, which needs a new protocol")
	}
}

func (c *comparison) schema(at string, old, now *Schema, f flow) {
	oldNull, nowNull := old.Nullable, now.Nullable
	if old.Ref != "" || now.Ref != "" {
		if old.Ref != "" && now.Ref != "" {
			key := seenKey{old.Ref, now.Ref, f}
			if c.seen[key] {
				old, now = nil, nil
			}
			c.seen[key] = true
		}
		if old != nil {
			old, now = c.old.resolve(old), c.now.resolve(now)
			oldNull, nowNull = oldNull || old.Nullable, nowNull || now.Nullable
		}
	}
	if f == toServer && oldNull && !nowNull && (now == nil || len(now.Types) > 0) {
		c.add(at, "null is no longer accepted")
	}
	if old == nil {
		return
	}
	if !c.types(at, old, now, f) {
		return
	}
	c.enum(at, old, now, f)
	if f == toServer {
		c.limits(at, old, now)
	}
	c.properties(at, old, now, f)
	if old.Items != nil && now.Items != nil {
		c.schema(at+"[]", old.Items, now.Items, f)
	}
}

func (s *Snapshot) resolve(x *Schema) *Schema {
	for x.Ref != "" {
		x = s.Schemas[x.Ref]
	}
	return x
}

// types reports whether the two are alike enough to compare further.
func (c *comparison) types(at string, old, now *Schema, f flow) bool {
	from, to := old, now
	if f != toServer {
		from, to = now, old
	}
	switch {
	case len(to.Types) == 0:
		return false // any JSON is read
	case f == toServer && slices.Equal(from.Types, []string{"integer"}) && slices.Equal(to.Types, []string{"number"}):
		return true
	case len(from.Types) == 0 || slices.ContainsFunc(from.Types, func(t string) bool { return !slices.Contains(to.Types, t) }):
		c.add(at, "the type changed from %s to %s", typeName(old), typeName(now))
		return false
	}
	if old.Format != now.Format {
		c.add(at, "the format changed from %q to %q", old.Format, now.Format)
	}
	if old.Encoding != now.Encoding {
		c.add(at, "the encoding changed from %q to %q", old.Encoding, now.Encoding)
	}
	return true
}

func typeName(s *Schema) string {
	if len(s.Types) == 0 {
		return "any"
	}
	return fmt.Sprint(s.Types)
}

func (c *comparison) enum(at string, old, now *Schema, f flow) {
	from, to := old.Enum, now.Enum
	if f == answer || f == toServer && len(to) == 0 {
		return
	}
	if f == payload {
		if from, to = now.Enum, old.Enum; len(to) == 0 {
			return
		}
	}
	if len(from) == 0 {
		c.add(at, "the accepted values changed from %v to %v", old.Enum, now.Enum)
		return
	}
	for _, v := range from {
		if slices.Contains(to, v) {
			continue
		}
		if f == payload {
			c.add(at, "older runners do not know the value %v", v)
		} else {
			c.add(at, "the value %v is no longer accepted", v)
		}
	}
}

func (c *comparison) limits(at string, old, now *Schema) {
	for _, l := range []struct {
		name     string
		old, now *float64
		lower    bool
	}{
		{"minimum", old.Minimum, now.Minimum, true},
		{"maximum", old.Maximum, now.Maximum, false},
		{"minLength", old.MinLength, now.MinLength, true},
		{"maxLength", old.MaxLength, now.MaxLength, false},
		{"minItems", old.MinItems, now.MinItems, true},
		{"maxItems", old.MaxItems, now.MaxItems, false},
	} {
		if l.now == nil {
			continue
		}
		if l.old == nil || l.lower && *l.now > *l.old || !l.lower && *l.now < *l.old {
			c.add(at, "%s is tighter", l.name)
		}
	}
	if now.Pattern != "" && now.Pattern != old.Pattern {
		c.add(at, "the pattern changed")
	}
}

func (c *comparison) properties(at string, old, now *Schema, f flow) {
	for _, name := range slices.Sorted(maps.Keys(old.Properties)) {
		at, p := at+"."+name, now.Properties[name]
		if p == nil {
			c.add(at, "the field was removed")
			continue
		}
		c.deprecated(at, p)
		c.schema(at, old.Properties[name], p, f)
	}
	if f == toServer {
		for _, name := range now.Required {
			if !slices.Contains(old.Required, name) {
				c.add(at+"."+name, "the field is now required")
			}
		}
	}
	switch {
	case old.Values == nil:
	case now.Values == nil:
		c.add(at, "fields with other names are gone")
	default:
		c.schema(at+".*", old.Values, now.Values, f)
	}
}
