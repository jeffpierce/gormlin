package dag

import (
	"fmt"
	"reflect"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// measureLiveRun charges all reachable live fields, including host-only
// fields. The caller reserves this charge before cloning and retains exclusive
// access to the source for both passes. The charge is a conservative logical
// memory bound, not a measurement of the Go allocator's heap overhead.
func measureLiveRun(run *runDoc, byteLimit int64) (int64, error) {
	if run == nil || byteLimit <= 0 {
		return 0, fmt.Errorf("run snapshot or budget is unavailable")
	}
	w := liveRunWalker{limit: uint64(byteLimit)}
	_, err := w.walk(reflect.ValueOf(run), 0, false)
	return int64(w.used), err
}

// cloneLiveRun preserves all typed in-process fields, including json:"-".
// The caller must first reserve a successful measurement of the same frozen
// source. No callbacks or storage operations are invoked.
func cloneLiveRun(run *runDoc) (*runDoc, error) {
	if run == nil {
		return nil, fmt.Errorf("run snapshot is unavailable")
	}
	w := liveRunWalker{limit: ^uint64(0)}
	v, err := w.walk(reflect.ValueOf(run), 0, true)
	if err != nil {
		return nil, err
	}
	return v.Interface().(*runDoc), nil
}

type liveRunWalker struct {
	used, limit uint64
	pointers    map[liveRunPointer]reflect.Value
}

type liveRunPointer struct {
	typ reflect.Type
	ptr uintptr
}

func (w *liveRunWalker) charge(n uint64) error {
	if n > w.limit-w.used {
		return fmt.Errorf("run snapshot exceeds its reserved budget")
	}
	w.used += n
	return nil
}

var liveSnapshotTime = reflect.TypeOf(time.Time{})
var liveSnapshotRevision = reflect.TypeOf(seam.ConfigRevision{})

func (w *liveRunWalker) walk(v reflect.Value, depth int, copyValue bool) (reflect.Value, error) {
	if !v.IsValid() {
		return v, nil
	}
	if depth > 128 {
		return reflect.Value{}, fmt.Errorf("run snapshot exceeds its nesting bound")
	}
	if err := w.charge(uint64(v.Type().Size())); err != nil {
		return reflect.Value{}, err
	}
	switch v.Kind() {
	case reflect.String:
		if err := w.charge(uint64(v.Len())); err != nil {
			return reflect.Value{}, err
		}
		return v, nil // Go strings are immutable.
	case reflect.Pointer:
		if v.IsNil() {
			return v, nil
		}
		// Account for the separately allocated object and clone memo entry.
		if err := w.charge(128); err != nil {
			return reflect.Value{}, err
		}
		key := liveRunPointer{typ: v.Type(), ptr: v.Pointer()}
		if copyValue {
			if prior, ok := w.pointers[key]; ok {
				return prior, nil
			}
			if w.pointers == nil {
				w.pointers = make(map[liveRunPointer]reflect.Value)
			}
			out := reflect.New(v.Type().Elem())
			w.pointers[key] = out
			elem, err := w.walk(v.Elem(), depth+1, true)
			if err != nil {
				return reflect.Value{}, err
			}
			out.Elem().Set(elem)
			return out, nil
		}
		elem, err := w.walk(v.Elem(), depth+1, copyValue)
		_ = elem
		return v, err
	case reflect.Interface:
		if v.IsNil() {
			return v, nil
		}
		elem, err := w.walk(v.Elem(), depth+1, copyValue)
		if err != nil || !copyValue {
			return v, err
		}
		out := reflect.New(v.Type()).Elem()
		out.Set(elem)
		return out, nil
	case reflect.Struct:
		if v.Type() == liveSnapshotRevision {
			// The private token is owned by the value. Charge it before the
			// public exact-token copier allocates, including both temporary and
			// retained byte copies.
			n := uint64(v.Field(0).Len())
			if n > (w.limit-w.used)/2 {
				return reflect.Value{}, fmt.Errorf("run snapshot exceeds its reserved budget")
			}
			if err := w.charge(n * 2); err != nil {
				return reflect.Value{}, err
			}
			if !copyValue {
				return v, nil
			}
			raw, err := v.Interface().(seam.ConfigRevision).MarshalJSON()
			if err != nil {
				return reflect.Value{}, err
			}
			var revision seam.ConfigRevision
			if err := revision.UnmarshalJSON(raw); err != nil {
				return reflect.Value{}, err
			}
			return reflect.ValueOf(revision), nil
		}
		// time.Time's private location pointer is immutable and copying the
		// value preserves its precise wall/monotonic identity.
		if v.Type() == liveSnapshotTime {
			return v, nil
		}
		var out reflect.Value
		if copyValue {
			out = reflect.New(v.Type()).Elem()
		}
		for i := 0; i < v.NumField(); i++ {
			if v.Type().Field(i).PkgPath != "" {
				return reflect.Value{}, fmt.Errorf("run snapshot contains unsupported private fields in %s", v.Type())
			}
			item, err := w.walk(v.Field(i), depth+1, copyValue)
			if err != nil {
				return reflect.Value{}, err
			}
			if copyValue {
				out.Field(i).Set(item)
			}
		}
		if copyValue {
			return out, nil
		}
		return v, nil
	case reflect.Slice:
		if v.IsNil() {
			return v, nil
		}
		if v.Type().Elem().Kind() == reflect.Uint8 {
			if err := w.charge(uint64(v.Len())); err != nil {
				return reflect.Value{}, err
			}
			if !copyValue {
				return v, nil
			}
			out := reflect.MakeSlice(v.Type(), v.Len(), v.Len())
			reflect.Copy(out, v)
			return out, nil
		}
		var out reflect.Value
		if copyValue {
			out = reflect.MakeSlice(v.Type(), v.Len(), v.Len())
		}
		for i := 0; i < v.Len(); i++ {
			item, err := w.walk(v.Index(i), depth+1, copyValue)
			if err != nil {
				return reflect.Value{}, err
			}
			if copyValue {
				out.Index(i).Set(item)
			}
		}
		if copyValue {
			return out, nil
		}
		return v, nil
	case reflect.Array:
		var out reflect.Value
		if copyValue {
			out = reflect.New(v.Type()).Elem()
		}
		for i := 0; i < v.Len(); i++ {
			item, err := w.walk(v.Index(i), depth+1, copyValue)
			if err != nil {
				return reflect.Value{}, err
			}
			if copyValue {
				out.Index(i).Set(item)
			}
		}
		if copyValue {
			return out, nil
		}
		return v, nil
	case reflect.Map:
		if v.IsNil() {
			return v, nil
		}
		// Charge per-entry bucket overhead as well as the entries themselves.
		if uint64(v.Len()) > (w.limit-w.used)/128 {
			return reflect.Value{}, fmt.Errorf("run snapshot exceeds its reserved budget")
		}
		if err := w.charge(uint64(v.Len()) * 128); err != nil {
			return reflect.Value{}, err
		}
		var out reflect.Value
		if copyValue {
			out = reflect.MakeMapWithSize(v.Type(), v.Len())
		}
		iter := v.MapRange()
		for iter.Next() {
			key, err := w.walk(iter.Key(), depth+1, copyValue)
			if err != nil {
				return reflect.Value{}, err
			}
			item, err := w.walk(iter.Value(), depth+1, copyValue)
			if err != nil {
				return reflect.Value{}, err
			}
			if copyValue {
				out.SetMapIndex(key, item)
			}
		}
		if copyValue {
			return out, nil
		}
		return v, nil
	case reflect.Func, reflect.Chan, reflect.UnsafePointer:
		if !v.IsZero() {
			return reflect.Value{}, fmt.Errorf("run snapshot contains unsupported live object %s", v.Type())
		}
		return v, nil
	default:
		return v, nil
	}
}
