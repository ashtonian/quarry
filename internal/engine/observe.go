package engine

import (
	"github.com/ashtonian/quarry/internal/sqlplan"
	"github.com/ashtonian/quarry/observe"
)

// Operation is a request: a verb a resource serves.
type Operation = observe.Operation

// The verbs a resource serves a client, which Operations names and the
// schema document lists (observe.OperationList…). The operations only a
// stage reports, such as a query or a transaction, are observe's.
const (
	OperationList    = observe.OperationList
	OperationFacets  = observe.OperationFacets
	OperationGet     = observe.OperationGet
	OperationCreate  = observe.OperationCreate
	OperationReplace = observe.OperationReplace
	OperationUpdate  = observe.OperationUpdate
	OperationDelete  = observe.OperationDelete
	OperationRestore = observe.OperationRestore
)

// PlanDescription describes a compiled plan for a log line or a trace.
type PlanDescription struct {
	// Operation is the verb the plan runs, as its stages report it: a
	// count's plan (BuildCount) is observe.OperationCount, a list's
	// OperationList.
	Operation Operation `json:"operation"`
	// Table is the resource's table, as an observe.Stage names it.
	Table  string                     `json:"table"`
	Stages []observe.StageDescription `json:"stages"`
}

// Describe describes the list's or the count's stages in the order they run.
func (p *ListPlan) Describe() PlanDescription {
	var stages []observe.StageDescription
	if !p.NoRows {
		stages = append(stages, observe.DescribeStage(observe.StagePage, "", p.Page.Args))
	}
	if p.Estimate != nil {
		stages = append(stages, observe.DescribeStage(observe.StageEstimate, "", p.Estimate.Args))
	}
	if p.Count != nil {
		stages = append(stages, observe.DescribeStage(observe.StageCount, "", p.Count.Args))
	}
	if p.Facets != nil {
		stages = append(stages, observe.DescribeStage(observe.StageFacets, "", p.Facets.Args))
	}
	if p.Groups != nil {
		stages = append(stages, observe.DescribeStage(observe.StageGroups, "", p.Groups.Args))
	}
	for _, field := range p.Include {
		stages = append(stages, observe.DescribeStage(observe.StageInclude, field, nil))
	}
	d := PlanDescription{Operation: p.request.Operation(), Table: p.table, Stages: stages}
	return d
}

// Describe describes the get's or the existence check's stages.
func (p *GetPlan) Describe() PlanDescription {
	var stages []observe.StageDescription
	if p.Rows != nil {
		stages = append(stages, observe.DescribeStage(observe.StagePage, "", p.Rows.Args))
	}
	for _, field := range p.Include {
		stages = append(stages, observe.DescribeStage(observe.StageInclude, field, nil))
	}
	d := PlanDescription{Operation: p.operation, Table: p.table, Stages: stages}
	return d
}

// describeBound describes the stage name of b: without parameters when b
// is compiled once the rows its write's first statement locked are known
// (sqlplan.Bound.Keyed), by its parameters otherwise.
func describeBound(name observe.StageName, b sqlplan.Bound) observe.StageDescription {
	if b.Keyed() {
		described := observe.DescribeStage(name, "", nil)
		return described
	}
	described := observe.DescribeStage(name, "", b.Args())
	return described
}

// Describe describes the update's stages in the order they run.
func (p *UpdatePlan) Describe() PlanDescription {
	var stages []observe.StageDescription
	if p.Current != nil {
		stages = append(stages, observe.DescribeStage(observe.StageCurrent, "", p.Current.Args))
	}
	if p.Lock != nil {
		stages = append(stages, observe.DescribeStage(observe.StageLock, "", p.Lock.Args))
	}
	if p.compiled.Conflict != nil {
		stages = append(stages, describeBound(observe.StageConflict, *p.compiled.Conflict))
	}
	stages = append(stages, describeBound(observe.StageOwner, p.compiled.Owner))
	if p.HasRelations() {
		stages = append(stages, observe.DescribeStage(observe.StageRelations, "", nil))
		if p.touches {
			stages = append(stages, observe.DescribeStage(observe.StageTouch, "", nil))
		}
		if p.computed {
			stages = append(stages, observe.DescribeStage(observe.StageReread, "", nil))
		}
	}
	operation := p.operation
	if operation == "" {
		operation = OperationUpdate
	}
	d := PlanDescription{Operation: operation, Table: p.table, Stages: stages}
	return d
}

// Describe describes the delete's stages in the order they run.
func (p *DeletePlan) Describe() PlanDescription {
	if p.Soft != nil {
		d := p.Soft.Describe()
		return d
	}
	stages := make([]observe.StageDescription, 0, len(p.compiled.Pairs)+3)
	if p.Lock != nil {
		stages = append(stages, observe.DescribeStage(observe.StageLock, "", p.Lock.Args))
	}
	if p.compiled.Reread != nil {
		stages = append(stages, describeBound(observe.StageReread, *p.compiled.Reread))
	}
	for _, pairs := range p.compiled.Pairs {
		stages = append(stages, describeBound(observe.StageRelations, pairs))
	}
	stages = append(stages, describeBound(observe.StageDelete, p.compiled.Owner))
	d := PlanDescription{Operation: OperationDelete, Table: p.table, Stages: stages}
	return d
}

// Describe describes the create's stages in the order they run.
func (p *CreatePlan) Describe() PlanDescription {
	stages := make([]observe.StageDescription, 0, len(p.Inserts)+2)
	for _, chunk := range p.Inserts {
		stages = append(stages, observe.DescribeStage(observe.StageInsert, "", chunk.Args))
	}
	relations := p.HasRelations()
	if relations {
		stages = append(stages, observe.DescribeStage(observe.StageRelations, "", nil))
	}
	rereads := p.Admits() || (relations && p.req.Resource.Computed)
	if rereads {
		stages = append(stages, observe.DescribeStage(observe.StageReread, "", nil))
	}
	d := PlanDescription{Operation: OperationCreate, Table: p.table, Stages: stages}
	return d
}

// Describe describes the batch's stages in the order they run.
func (p *UpdateBatchPlan) Describe() PlanDescription {
	stages := make([]observe.StageDescription, 0, 2*len(p.Chunks))
	for _, chunk := range p.Chunks {
		stages = append(stages, observe.DescribeStage(observe.StageCurrent, "", chunk.Current.Args))
	}
	for _, chunk := range p.Chunks {
		if chunk.Owner != nil {
			stages = append(stages, observe.DescribeStage(observe.StageOwner, "", chunk.Owner.Args))
		}
	}
	d := PlanDescription{Operation: observe.OperationUpdateBatch, Table: p.table, Stages: stages}
	return d
}
