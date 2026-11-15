package palace

import (
	"errors"
	"reflect"
	"time"
)

// Metadata in old Palace files is interface-valued. Copy it without changing
// concrete types or leaving a path back into a Store-owned row. Unsupported
// mutable shapes are refused; the caller must not publish a partial copy.
var errMetadataDetachUnsupported = errors.New("palace: metadata contains a value that cannot be safely detached")

var metadataTimeType = reflect.TypeOf(time.Time{})

type metadataVisit struct {
	typ      reflect.Type
	address  uintptr
	length   int
	capacity int
}

type metadataTask struct {
	source reflect.Value
	target reflect.Value
	commit func()
}

// detachMetadata is iterative so arbitrarily deep acyclic metadata does not
// exhaust the goroutine stack. Identity memoization preserves supported cycles.
func detachMetadata(metadata map[string]interface{}) (map[string]interface{}, error) {
	if metadata == nil {
		return nil, nil
	}
	source := reflect.ValueOf(metadata)
	target := reflect.New(source.Type()).Elem()
	work := []metadataTask{{source: source, target: target}}
	seen := make(map[metadataVisit]reflect.Value)
	for len(work) > 0 {
		task := work[len(work)-1]
		work = work[:len(work)-1]
		if task.commit != nil {
			task.commit()
			continue
		}
		v, dst := task.source, task.target
		switch v.Kind() {
		case reflect.Interface:
			if v.IsNil() {
				dst.SetZero()
				continue
			}
			value := reflect.New(v.Elem().Type()).Elem()
			work = append(work, metadataTask{commit: func() { dst.Set(value) }}, metadataTask{source: v.Elem(), target: value})
		case reflect.Map:
			if v.IsNil() {
				dst.SetZero()
				continue
			}
			key := metadataVisit{typ: v.Type(), address: v.Pointer()}
			if previous, ok := seen[key]; ok {
				dst.Set(previous)
				continue
			}
			copyMap := reflect.MakeMapWithSize(v.Type(), v.Len())
			seen[key] = copyMap
			dst.Set(copyMap)
			iter := v.MapRange()
			for iter.Next() {
				keyValue := iter.Key()
				if !metadataSafeMapKey(keyValue) {
					return nil, errMetadataDetachUnsupported
				}
				value := reflect.New(v.Type().Elem()).Elem()
				work = append(work, metadataTask{commit: func() { copyMap.SetMapIndex(keyValue, value) }}, metadataTask{source: iter.Value(), target: value})
			}
		case reflect.Slice:
			if v.IsNil() {
				dst.SetZero()
				continue
			}
			key := metadataVisit{typ: v.Type(), address: v.Pointer(), length: v.Len(), capacity: v.Cap()}
			if previous, ok := seen[key]; ok && v.Len() != 0 {
				dst.Set(previous)
				continue
			}
			copySlice := reflect.MakeSlice(v.Type(), v.Len(), v.Len())
			if v.Len() != 0 {
				seen[key] = copySlice
			}
			dst.Set(copySlice)
			for i := 0; i < v.Len(); i++ {
				work = append(work, metadataTask{source: v.Index(i), target: copySlice.Index(i)})
			}
		case reflect.Pointer:
			if v.IsNil() {
				dst.SetZero()
				continue
			}
			key := metadataVisit{typ: v.Type(), address: v.Pointer()}
			if previous, ok := seen[key]; ok {
				dst.Set(previous)
				continue
			}
			copyPtr := reflect.New(v.Type().Elem())
			if copyPtr.Type() != v.Type() {
				copyPtr = copyPtr.Convert(v.Type())
			}
			seen[key] = copyPtr
			dst.Set(copyPtr)
			work = append(work, metadataTask{source: v.Elem(), target: copyPtr.Elem()})
		case reflect.Array:
			for i := 0; i < v.Len(); i++ {
				work = append(work, metadataTask{source: v.Index(i), target: dst.Index(i)})
			}
		case reflect.Struct:
			if v.Type() == metadataTimeType {
				dst.Set(v) // time.Time exposes no mutator for its location internals.
				continue
			}
			dst.Set(v)
			for i := 0; i < v.NumField(); i++ {
				if v.Type().Field(i).PkgPath != "" {
					if !metadataImmutableValue(v.Field(i)) {
						return nil, errMetadataDetachUnsupported
					}
					continue
				}
				work = append(work, metadataTask{source: v.Field(i), target: dst.Field(i)})
			}
		case reflect.Chan, reflect.Func, reflect.UnsafePointer:
			if !v.IsNil() {
				return nil, errMetadataDetachUnsupported
			}
			dst.SetZero()
		default:
			dst.Set(v)
		}
	}
	return target.Interface().(map[string]interface{}), nil
}

// A pointer-bearing map key cannot both retain its lookup identity and be
// detached from the original pointer, so refuse it instead of guessing.
func metadataSafeMapKey(value reflect.Value) bool { return metadataImmutableValue(value) }

func metadataImmutableValue(value reflect.Value) bool {
	stack := []reflect.Value{value}
	for len(stack) != 0 {
		v := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		switch v.Kind() {
		case reflect.Interface:
			if !v.IsNil() {
				stack = append(stack, v.Elem())
			}
		case reflect.Struct:
			for i := 0; i < v.NumField(); i++ {
				stack = append(stack, v.Field(i))
			}
		case reflect.Array:
			for i := 0; i < v.Len(); i++ {
				stack = append(stack, v.Index(i))
			}
		case reflect.Map, reflect.Slice, reflect.Pointer, reflect.Chan, reflect.Func, reflect.UnsafePointer:
			if !v.IsNil() {
				return false
			}
		}
	}
	return true
}
