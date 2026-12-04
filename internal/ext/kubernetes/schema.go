package kubernetes

import (
	"bytes"
	"errors"
	"fmt"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"
	chart "helm.sh/helm/v4/pkg/chart/v2"
)

// schemaURL is where a chart's values.schema.json sits for the compiler,
// as Helm places it.
const schemaURL = "file:///values.schema.json"

// validateSchemas holds values, a chart's values coalesced, to the
// values.schema.json of c and of each subchart that has values, as helm
// template does. Helm's own validation resolves a reference the schema
// makes with loaders of its own: an http or https URL with a client of its
// own transport, which Offline's does not reach, and a file URL from the
// machine's disk. The render validates in its place with a loader that
// refuses both (noFetch), so a schema reads nothing errata did not send.
func validateSchemas(c *chart.Chart, values map[string]any) error {
	var sb strings.Builder
	if c.Schema != nil {
		if err := validateSchema(values, c.Schema); err != nil {
			fmt.Fprintf(&sb, "%s:\n%s", c.Name(), err)
		}
	}
	for _, sub := range c.Dependencies() {
		validateSub(&sb, sub, values[sub.Name()])
	}
	if sb.Len() > 0 {
		return errors.New(sb.String())
	}
	return nil
}

// validateSub writes to sb why raw, the values of the subchart sub, do
// not meet sub's schemas, as Helm does: values that are not a map, or
// what validateSchemas finds in them. A subchart with no values is not
// checked.
func validateSub(sb *strings.Builder, sub *chart.Chart, raw any) {
	if raw == nil {
		return
	}
	subValues, ok := raw.(map[string]any)
	if !ok {
		fmt.Fprintf(sb, "%s:\ninvalid type for values: expected object (map), got %T\n", sub.Name(), raw)
		return
	}
	if err := validateSchemas(sub, subValues); err != nil {
		sb.WriteString(err.Error())
	}
}

// validateSchema holds values to one schema, as Helm's
// ValidateAgainstSingleSchema does, with noFetch for its loader.
func validateSchema(values map[string]any, schemaJSON []byte) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("unable to validate schema: %v", r)
		}
	}()
	schema, err := jsonschema.UnmarshalJSON(bytes.NewReader(schemaJSON))
	if err != nil {
		return err
	}
	compiler := jsonschema.NewCompiler()
	compiler.UseLoader(noFetch{})
	if err := compiler.AddResource(schemaURL, schema); err != nil {
		return err
	}
	validator, err := compiler.Compile(schemaURL)
	if err != nil {
		return err
	}
	return validator.Validate(values)
}

// noFetch is the loader of a schema's references: a urn reads as the
// schema that admits anything, as Helm reads a urn it cannot resolve, and
// any other is refused. The metaschemas a $schema names are the
// compiler's own and reach no loader.
type noFetch struct{}

// Load refuses url, but for a urn.
func (noFetch) Load(url string) (any, error) {
	if strings.HasPrefix(url, "urn:") {
		return true, nil
	}
	return nil, fmt.Errorf("values.schema.json refers to %s, which errata did not send; errata fetches nothing, so a schema refers only within itself", url)
}
