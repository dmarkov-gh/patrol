package patrol

import (
	"maps"
	"reflect"
	"strings"

	"patrol/internal/features"
)

// commonOf is the common blocks of a section, nil for a value that holds none.
func commonOf(sec any) *features.Common {
	v := reflect.ValueOf(sec)
	if v.Kind() != reflect.Pointer || v.Elem().Kind() != reflect.Struct {
		return nil
	}

	c := v.Elem().FieldByName("Common")
	if !c.IsValid() {
		return nil
	}

	cc, _ := reflect.TypeAssert[*features.Common](c.Addr())

	return cc
}

// inlineOf is the inline struct of type T of the section sec, nil for a section with none.
func inlineOf[T any](sec any) *T {
	v := reflect.ValueOf(sec)
	if v.Kind() != reflect.Pointer || v.Elem().Kind() != reflect.Struct {
		return nil
	}

	for i := range v.Elem().NumField() {
		if f := v.Elem().Field(i); v.Elem().Type().Field(i).Anonymous && f.Type() == reflect.TypeFor[T]() && f.CanAddr() {
			t, _ := reflect.TypeAssert[*T](f.Addr())

			return t
		}
	}

	return nil
}

// fieldOf is the field of the section sec that yaml knows as key.
func fieldOf[T any](sec any, key string) (v T, ok bool) {
	if f, found := yamlFields(reflect.ValueOf(sec))[key]; found {
		v, ok = reflect.TypeAssert[T](f)
	}

	return v, ok
}

// fillTuning gives the tuning fields of sec the values of the defaults, which a file's keys then replace.
func fillTuning(sec any, defaults *Tuning) {
	src := reflect.ValueOf(defaults).Elem()

	for name, field := range yamlFields(reflect.ValueOf(sec)) {
		if d := byYAML(src, name); d.IsValid() && d.Type() == field.Type() {
			field.Set(d)
		}
	}
}

// byYAML is the field of the struct v that yaml knows as name, invalid for none.
func byYAML(v reflect.Value, name string) reflect.Value {
	for n, f := range yamlFields(v.Addr()) {
		if n == name {
			return f
		}
	}

	return reflect.Value{}
}

// yamlFields are the settable fields of the struct p points to by their yaml names, inline structs flattened.
func yamlFields(p reflect.Value) map[string]reflect.Value {
	out := map[string]reflect.Value{}

	if p.Kind() != reflect.Pointer || p.Elem().Kind() != reflect.Struct {
		return out
	}

	v := p.Elem()

	for i := range v.NumField() {
		f, sf := v.Field(i), v.Type().Field(i)
		name, opts, _ := strings.Cut(sf.Tag.Get("yaml"), ",")

		switch {
		case !sf.IsExported() || name == "-":
		case strings.Contains(opts, "inline") && f.Kind() == reflect.Struct:
			maps.Copy(out, yamlFields(f.Addr()))
		case name != "" && f.CanSet():
			out[name] = f
		}
	}

	return out
}

// valueOf is v without its pointers, invalid for a nil one.
func valueOf(v any) reflect.Value {
	val := reflect.ValueOf(v)
	for val.Kind() == reflect.Pointer {
		if val.IsNil() {
			return reflect.Value{}
		}

		val = val.Elem()
	}

	return val
}

// putInline sets the inline struct of the section sec that has the type of val.
func putInline(sec any, val reflect.Value) {
	put := reflect.ValueOf(sec).Elem()

	for i := range put.NumField() {
		if f := put.Field(i); put.Type().Field(i).Anonymous && f.Type() == val.Type() && f.CanSet() {
			f.Set(val)
		}
	}
}

// putField sets the field f to val, through a new pointer when f is one.
func putField(f, val reflect.Value) {
	switch {
	case val.Type().AssignableTo(f.Type()):
		f.Set(val)
	case f.Kind() == reflect.Pointer && val.Type().AssignableTo(f.Type().Elem()):
		p := reflect.New(f.Type().Elem())
		p.Elem().Set(val)
		f.Set(p)
	}
}
