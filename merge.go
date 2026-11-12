package main

import (
	"encoding/json"

	"github.com/hashicorp/terraform-plugin-framework-jsontypes/jsontypes"
)

func overlay(live map[string]any, values jsontypes.Normalized) (map[string]any, error) {
	if live == nil {
		live = map[string]any{}
	}
	if values.IsNull() || values.IsUnknown() {
		return live, nil
	}
	var desired map[string]any
	if err := json.Unmarshal([]byte(values.ValueString()), &desired); err != nil {
		return nil, err
	}
	for k, v := range desired {
		live[k] = v
	}
	return live, nil
}

func project(live map[string]any, values jsontypes.Normalized) (jsontypes.Normalized, error) {
	if values.IsNull() || values.IsUnknown() {
		return values, nil
	}
	var managed map[string]any
	if err := json.Unmarshal([]byte(values.ValueString()), &managed); err != nil {
		return values, err
	}
	out := map[string]any{}
	for k := range managed {
		if v, ok := live[k]; ok {
			out[k] = v
		}
	}
	b, err := json.Marshal(out)
	if err != nil {
		return values, err
	}
	return jsontypes.NewNormalizedValue(string(b)), nil
}
