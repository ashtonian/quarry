// Package engine is everything of quarry's root package that does not
// depend on a row type: declaring a resource (Define, Declaration) and
// binding it to a provider (Core); parsing and validating requests;
// composing each request over the resource's descriptor
// (internal/backend), running it on the SQL executor (internal/sqlexec)
// and scanning its rows into the row type through reflection; and the
// models, relations, schema documents and registry built on them. Go
// compiles a generic type's methods once for each type argument, so the
// root package keeps only what needs T and forwards the rest here, where
// it compiles once.
//
// The root package is the API: each type an application reads is declared
// there, with its documentation, and each function and method there
// forwards to its counterpart here, whose comment says in one line what it
// is. A root struct of exported fields (Scope, ListInput) has an identical
// struct here and converts to it; an opaque root type (ListRequest,
// Provider) is a defined type over the one here; and a type with nothing
// for a caller to read (the options, Target) is an alias to the one here.
// A generic root type embeds a Handle, which only quarry's packages can
// make (Wrap) or open (Of), so another quarry package can reach the
// engine value behind a *quarry.Resource[T] without the root package
// exporting it.
//
// The engine imports neither the root package nor any package that does.
// The engine cannot name a generic root type, so the root package hands it
// what needs T as values and funcs when it builds the engine value
// (Declaration.Gen, Declaration.PartialRow, Definition.ResourceOf). It is
// internal so that only quarry's own packages build on it.
package engine
