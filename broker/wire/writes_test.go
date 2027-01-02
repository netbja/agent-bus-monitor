package wire

import (
	"reflect"
	"testing"

	"github.com/netbja/agent-bus-monitor/broker"
)

// Writes finds the writes of a request wherever its type can carry some, so a new kind
// of request cannot bring one that the broker does not look at.
func TestWritesAreAllOfThem(t *testing.T) {
	var r Request
	want := fill(reflect.ValueOf(&r).Elem())
	if got := len(r.Writes()); got != want || want < 3 {
		t.Errorf("%d writes of %d", got, want)
	}
}

// fill puts one write in each place under v that holds some, and counts them.
func fill(v reflect.Value) (n int) {
	if v.Type() == reflect.TypeFor[[]broker.Write]() {
		v.Set(reflect.ValueOf([]broker.Write{broker.Drop("x")}))
		return 1
	}
	switch v.Kind() {
	case reflect.Pointer:
		if v.Type().Elem().Kind() == reflect.Struct {
			v.Set(reflect.New(v.Type().Elem()))
			n = fill(v.Elem())
		}
	case reflect.Slice:
		if v.Type().Elem().Kind() == reflect.Struct {
			v.Set(reflect.MakeSlice(v.Type(), 1, 1))
			n = fill(v.Index(0))
		}
	case reflect.Struct:
		if v.Type().PkgPath() == "time" {
			return 0
		}
		for i := range v.NumField() {
			if v.Field(i).CanSet() {
				n += fill(v.Field(i))
			}
		}
	}
	return n
}
