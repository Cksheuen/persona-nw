// Package evawatch reads the local eva core's task runs and memory digest over
// loopback, derives the human-like notices of spec-humanlike.md §2–3, coalesces
// and rate-limits Persona pushes with a durable receipt book, and renders the
// briefing's "eva" section.
//
// It is application code: clock, HTTP IO and persisted bookkeeping. The
// assistant root package owns the eva URL setting, the hub push adapter and the
// briefing ports; evawatch knows neither Service nor assistantwire, so the rules
// and the limiter stay pure and testable.
//
//persona:layer application
package evawatch
