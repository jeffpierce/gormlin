package dag

import (
	"fmt"
	"reflect"
	"strings"
)

// runEntriesPresent refuses a saved run whose task or attempt list holds a
// null entry: every reader dereferences them. The saved body is otherwise
// used as decoded; it is not re-compared with the envelope or re-encoded.
func runEntriesPresent(run *runDoc) error {
	if run == nil {
		return fmt.Errorf("the DAG run is unavailable")
	}
	for _, task := range run.Tasks {
		if task == nil {
			return fmt.Errorf("the DAG task is unavailable")
		}
		for _, attempt := range task.Attempts {
			if attempt == nil {
				return fmt.Errorf("the DAG attempt is unavailable")
			}
		}
	}
	return nil
}

// hasUnretainedRunFields reports a nonzero json:"-" field anywhere in the
// typed run tree (exact_run.go keeps such live fields when it picks a copy).
func hasUnretainedRunFields(v reflect.Value, seen map[uintptr]bool) bool {
	if !v.IsValid() {
		return false
	}
	switch v.Kind() {
	case reflect.Interface:
		if v.IsNil() {
			return false
		}
		return hasUnretainedRunFields(v.Elem(), seen)
	case reflect.Pointer:
		if v.IsNil() {
			return false
		}
		p := v.Pointer()
		if seen[p] {
			return false
		}
		seen[p] = true
		return hasUnretainedRunFields(v.Elem(), seen)
	case reflect.Struct:
		t := v.Type()
		for i := 0; i < v.NumField(); i++ {
			field := t.Field(i)
			if field.PkgPath != "" {
				continue
			}
			if strings.Split(field.Tag.Get("json"), ",")[0] == "-" {
				if !v.Field(i).IsZero() {
					return true
				}
				continue
			}
			if hasUnretainedRunFields(v.Field(i), seen) {
				return true
			}
		}
	case reflect.Slice, reflect.Array:
		if v.Type().Elem().Kind() == reflect.Uint8 {
			return false
		}
		for i := 0; i < v.Len(); i++ {
			if hasUnretainedRunFields(v.Index(i), seen) {
				return true
			}
		}
	case reflect.Map:
		iter := v.MapRange()
		for iter.Next() {
			if hasUnretainedRunFields(iter.Value(), seen) {
				return true
			}
		}
	}
	return false
}
