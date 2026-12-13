package januastageretire

import (
	"reflect"
	"testing"

	"github.com/stretchr/testify/require"
)

// The preflight's only native surface must stay read-only. A mutating method
// on Reader needs a separately reviewed change, not an edit to this list.
func TestReaderExposesOnlyGetAndList(t *testing.T) {
	reader := reflect.TypeOf((*Reader)(nil)).Elem()
	methods := []string{}
	for i := 0; i < reader.NumMethod(); i++ {
		methods = append(methods, reader.Method(i).Name)
	}
	require.Equal(t, []string{"Get", "List"}, methods)
}

func TestPreflightIssuesOnlyGetAndList(t *testing.T) {
	f := newFixture(t)
	f.run(t)
	require.Len(t, f.reader.calls, 16)
	for _, call := range f.reader.calls {
		require.Regexp(t, `^(get|list) `, call)
	}
}

func TestOrderAndListsCoverEveryPreflightRead(t *testing.T) {
	f := newFixture(t)
	f.run(t)
	allowed := map[string]bool{}
	for resource, namespace := range Lists() {
		allowed["list "+resource.Resource+"/"+namespace] = true
	}
	for _, coordinate := range Order() {
		allowed["get "+objectKey(coordinate.Resource, coordinate.Namespace, coordinate.Name)] = true
	}
	require.Len(t, allowed, len(f.reader.calls))
	for _, call := range f.reader.calls {
		require.True(t, allowed[call], call)
	}
}
