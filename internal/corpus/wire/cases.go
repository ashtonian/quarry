//go:build integration

// Package wire holds the corpus's cases of the wire fixture the SDKs are
// held to (testdata/sdk_wire.json): the requests a client sends and the
// answers quarryhttp's routes give them on every engine. Document is the
// OpenAPI document of those routes.
package wire

import (
	"github.com/ashtonian/quarry/internal/corpus/kit"
)

// Cases are the cases of the corpus this package holds, grouped by the file
// that holds them.
func Cases() []kit.Case {
	cases := []kit.Case{
		{Name: "FacetExternalName", Run: facetExternalName},
		{Name: "RelatedTags", Run: relatedTags},
		{Name: "BodyRefusals", Run: bodyRefusals},
		{Name: "MalformedPreconditions", Run: malformedPreconditions},
		{Name: "MinimalBatches", Run: minimalBatches},
		{Name: "QuotedRelationKeys", Run: quotedRelationKeys},
		{Name: "RequiredPreconditions", Run: requiredPreconditions},
		{Name: "SDKWire", Run: sdkWireFixture},
		{Name: "TagsNamedVersion", Run: namedVersionTags},
		{Name: "UntaggableWrites", Run: untaggableWrites},
	}
	return cases
}
