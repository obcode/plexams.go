package graph

import (
	"reflect"
	"testing"

	"github.com/obcode/plexams.go/graph/model"
)

// Every setting the client sends must reach the stored config. Fills each field of the
// input with a non-zero value and expects no zero field in the result -- so a field
// added to the schema but forgotten in generationConfigFromInput fails here instead of
// being silently reset on every save.
func TestGenerationConfigFromInputCopiesEveryField(t *testing.T) {
	var input model.GenerationConfigInput
	in := reflect.ValueOf(&input).Elem()
	for i := 0; i < in.NumField(); i++ {
		f := in.Field(i)
		switch f.Kind() {
		case reflect.Int:
			f.SetInt(int64(7 + i))
		case reflect.Float64:
			f.SetFloat(float64(i) + 0.5)
		case reflect.String:
			f.SetString("X") // enums are strings; validity is not the point here
		case reflect.Pointer:
			v := reflect.New(f.Type().Elem())
			switch v.Elem().Kind() {
			case reflect.Int:
				v.Elem().SetInt(int64(7 + i))
			case reflect.Float64:
				v.Elem().SetFloat(float64(i) + 0.5)
			default:
				t.Fatalf("input field %s: pointer to %s, which this test does not know how to fill", in.Type().Field(i).Name, v.Elem().Kind())
			}
			f.Set(v)
		default:
			t.Fatalf("input field %s has kind %s, which this test does not know how to fill", in.Type().Field(i).Name, f.Kind())
		}
	}

	out := reflect.ValueOf(generationConfigFromInput(input)).Elem()
	for i := 0; i < out.NumField(); i++ {
		name := out.Type().Field(i).Name
		if _, ok := in.Type().FieldByName(name); !ok {
			continue // not settable by the client
		}
		if out.Field(i).IsZero() {
			t.Errorf("%s is sent by the client but not copied into the stored config", name)
		}
	}
	for i := 0; i < in.NumField(); i++ {
		name := in.Type().Field(i).Name
		if _, ok := out.Type().FieldByName(name); !ok {
			t.Errorf("input field %s has no counterpart in GenerationConfig", name)
		}
	}
}
