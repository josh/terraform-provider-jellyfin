package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"reflect"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
)

var errUnknown = errors.New("value is not known yet")

func overlay(live map[string]any, values types.Dynamic) (map[string]any, error) {
	if live == nil {
		live = map[string]any{}
	}
	if values.IsNull() || values.IsUnderlyingValueNull() {
		return live, nil
	}
	desired, err := objectToJSON(values)
	if err != nil {
		return nil, err
	}
	for k, v := range desired {
		live[k] = v
	}
	return live, nil
}

// project reads back only the keys values manages. Keys whose live value
// still equals the prior one keep the prior value as-is, type included, so a
// refresh never turns a list into a tuple or reparses a number.
func project(live map[string]any, values types.Dynamic) (types.Dynamic, error) {
	if values.IsNull() || values.IsUnknown() || values.IsUnderlyingValueNull() {
		return values, nil
	}
	managed, err := objectToJSON(values)
	if err != nil {
		return values, err
	}
	out := map[string]any{}
	for k := range managed {
		if v, ok := live[k]; ok {
			out[k] = v
		}
	}
	if jsonEqual(out, managed) {
		return values, nil
	}
	var prior map[string]attr.Value
	if obj, ok := values.UnderlyingValue().(basetypes.ObjectValue); ok {
		prior = obj.Attributes()
	}
	attrs := make(map[string]attr.Value, len(out))
	attrTypes := make(map[string]attr.Type, len(out))
	for k, lv := range out {
		a, err := fromJSON(lv)
		if err != nil {
			return values, err
		}
		if p, ok := prior[k]; ok {
			if pj, err := toJSON(p); err == nil && jsonEqual(pj, lv) {
				a = p
			}
		}
		attrs[k] = a
		attrTypes[k] = a.Type(context.Background())
	}
	obj, diags := basetypes.NewObjectValue(attrTypes, attrs)
	if diags.HasError() {
		return values, fmt.Errorf("building read value: %v", diags)
	}
	return basetypes.NewDynamicValue(obj), nil
}

func dynamicFromJSONString(s *string) (types.Dynamic, error) {
	if s == nil {
		return types.DynamicNull(), nil
	}
	var v any
	if err := json.Unmarshal([]byte(*s), &v); err != nil {
		return types.DynamicNull(), err
	}
	out, err := fromJSON(v)
	if err != nil {
		return types.DynamicNull(), err
	}
	return basetypes.NewDynamicValue(out), nil
}

func objectToJSON(values types.Dynamic) (map[string]any, error) {
	v, err := toJSON(values)
	if err != nil {
		return nil, err
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("expected an object, got %T", v)
	}
	return m, nil
}

func toJSON(v attr.Value) (any, error) {
	if v == nil || v.IsNull() {
		return nil, nil
	}
	if v.IsUnknown() {
		return nil, errUnknown
	}
	switch v := v.(type) {
	case basetypes.DynamicValue:
		if v.IsUnderlyingValueUnknown() {
			return nil, errUnknown
		}
		return toJSON(v.UnderlyingValue())
	case basetypes.ObjectValue:
		return mapToJSON(v.Attributes())
	case basetypes.MapValue:
		return mapToJSON(v.Elements())
	case basetypes.TupleValue:
		return sliceToJSON(v.Elements())
	case basetypes.ListValue:
		return sliceToJSON(v.Elements())
	case basetypes.SetValue:
		return sliceToJSON(v.Elements())
	case basetypes.StringValue:
		return v.ValueString(), nil
	case basetypes.BoolValue:
		return v.ValueBool(), nil
	case basetypes.NumberValue:
		f := v.ValueBigFloat()
		if f.IsInt() {
			return json.Number(f.Text('f', 0)), nil
		}
		return json.Number(f.Text('g', -1)), nil
	case basetypes.Int64Value:
		return v.ValueInt64(), nil
	case basetypes.Float64Value:
		return v.ValueFloat64(), nil
	}
	return nil, fmt.Errorf("unsupported value type %T", v)
}

func mapToJSON(elems map[string]attr.Value) (map[string]any, error) {
	out := make(map[string]any, len(elems))
	for k, e := range elems {
		j, err := toJSON(e)
		if err != nil {
			return nil, err
		}
		out[k] = j
	}
	return out, nil
}

func sliceToJSON(elems []attr.Value) ([]any, error) {
	out := make([]any, len(elems))
	for i, e := range elems {
		j, err := toJSON(e)
		if err != nil {
			return nil, err
		}
		out[i] = j
	}
	return out, nil
}

func fromJSON(v any) (attr.Value, error) {
	switch v := v.(type) {
	case nil:
		return types.DynamicNull(), nil
	case bool:
		return types.BoolValue(v), nil
	case string:
		return types.StringValue(v), nil
	case float64:
		return types.NumberValue(big.NewFloat(v)), nil
	case json.Number:
		f, _, err := big.ParseFloat(string(v), 10, 512, big.ToNearestEven)
		if err != nil {
			return nil, err
		}
		return types.NumberValue(f), nil
	case []any:
		elems := make([]attr.Value, len(v))
		elemTypes := make([]attr.Type, len(v))
		for i, e := range v {
			ev, err := fromJSON(e)
			if err != nil {
				return nil, err
			}
			elems[i] = ev
			elemTypes[i] = ev.Type(context.Background())
		}
		out, diags := basetypes.NewTupleValue(elemTypes, elems)
		if diags.HasError() {
			return nil, fmt.Errorf("building tuple: %v", diags)
		}
		return out, nil
	case map[string]any:
		attrs := make(map[string]attr.Value, len(v))
		attrTypes := make(map[string]attr.Type, len(v))
		for k, e := range v {
			ev, err := fromJSON(e)
			if err != nil {
				return nil, err
			}
			attrs[k] = ev
			attrTypes[k] = ev.Type(context.Background())
		}
		out, diags := basetypes.NewObjectValue(attrTypes, attrs)
		if diags.HasError() {
			return nil, fmt.Errorf("building object: %v", diags)
		}
		return out, nil
	}
	return nil, fmt.Errorf("unsupported JSON value %T", v)
}

func jsonEqual(a, b any) bool {
	return reflect.DeepEqual(canonical(a), canonical(b))
}

func canonical(v any) any {
	b, err := json.Marshal(v)
	if err != nil {
		return v
	}
	var out any
	if err := json.Unmarshal(b, &out); err != nil {
		return v
	}
	return out
}
