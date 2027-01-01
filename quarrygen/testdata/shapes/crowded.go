package shapes

// Crowded declares a document array twice, one a client appends to and one
// it does not.
type Crowded struct {
	ID    string `json:"id"    db:"id"    quarry:"filter"`
	Steps []Step `json:"steps" db:"steps" quarry:"filter,patch" patch_ops:"replace,array_append"`
	Fixed []Step `json:"fixed" db:"fixed" quarry:"filter,patch" patch_ops:"replace"`
}

// Step declares a member under every name a document array's handle gives a
// method of its own.
type Step struct {
	Append       bool `json:"append"       quarry:"filter"`
	Asc          bool `json:"asc"          quarry:"filter"`
	Contains     bool `json:"contains"     quarry:"filter"`
	Desc         bool `json:"desc"         quarry:"filter"`
	Eq           bool `json:"eq"           quarry:"filter"`
	Every        bool `json:"every"        quarry:"filter"`
	Exists       bool `json:"exists"       quarry:"filter"`
	ExpandField  bool `json:"expandField"  quarry:"filter"`
	FacetField   bool `json:"facetField"   quarry:"filter"`
	HasKey       bool `json:"has_key"      quarry:"filter"`
	IncludeField bool `json:"includeField" quarry:"filter"`
	Ne           bool `json:"ne"           quarry:"filter"`
	None         bool `json:"none"         quarry:"filter"`
	NotNull      bool `json:"not_null"     quarry:"filter"`
	Null         bool `json:"null"         quarry:"filter"`
	OptionalEq   bool `json:"optional_eq"  quarry:"filter"`
	Some         bool `json:"some"         quarry:"filter"`
}
