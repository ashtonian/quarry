package quarrygen

import (
	"encoding/json"
	"fmt"
	"go/token"
	"path"
	"strings"

	"github.com/ashtonian/quarry/client"
)

// WriteSchema generates SDK catalogs from a served schema response or schema list.
// rows maps each resource to the import path and type of its SDK model (example.org/sdk.Device).
func WriteSchema(dir string, data []byte, rows map[string]string) error {
	err := (Options{}).WriteSchema(dir, data, rows)
	return err
}

// WriteSchema is WriteSchema under o.
func (o Options) WriteSchema(dir string, data []byte, rows map[string]string) error {
	models, err := servedModels(data, rows)
	if err != nil {
		return err
	}
	err = o.write(dir, models)
	return err
}

func servedModels(data []byte, rows map[string]string) (models, error) {
	var envelope struct {
		Schemas json.RawMessage `json:"schemas"`
	}
	err := json.Unmarshal(data, &envelope)
	if err != nil {
		return models{}, err
	}
	var docs []client.Schema
	if envelope.Schemas != nil {
		err = json.Unmarshal(envelope.Schemas, &docs)
	} else {
		var doc client.Schema
		err = json.Unmarshal(data, &doc)
		docs = []client.Schema{doc}
	}
	if err != nil {
		return models{}, err
	}
	if len(docs) == 0 {
		err = fmt.Errorf("quarrygen: empty schema list")
		return models{}, err
	}
	run := models{targets: make(map[string]model, len(rows))}
	for resource, full := range rows {
		i := strings.LastIndexByte(full, '.')
		if i < 1 || !token.IsIdentifier(full[i+1:]) || !token.IsExported(full[i+1:]) {
			err = fmt.Errorf("quarrygen: %q needs an SDK row import/path.Type", resource)
			return models{}, err
		}
		pkgPath := full[:i]
		run.targets[resource] = model{pkg: path.Base(pkgPath), path: pkgPath, name: full[i+1:]}
	}
	for _, doc := range docs {
		m, ok := run.targets[doc.Resource]
		if !ok {
			err = fmt.Errorf("quarrygen: missing SDK row for resource %q", doc.Resource)
			return models{}, err
		}
		m.schema = doc
		run.chosen = append(run.chosen, m)
	}
	return run, nil
}
