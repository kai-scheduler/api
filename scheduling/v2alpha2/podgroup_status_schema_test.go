// Copyright 2026 NVIDIA CORPORATION
// SPDX-License-Identifier: Apache-2.0

package v2alpha2

import (
	"os"
	"testing"

	"github.com/stretchr/testify/require"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"sigs.k8s.io/yaml"
)

// The generated merge topology is part of the status ownership contract.
func TestSchedulingStatusMergeTopology(t *testing.T) {
	data, err := os.ReadFile("../../config/crd/scheduling.run.ai_podgroups.yaml")
	require.NoError(t, err)
	var crd apiextensionsv1.CustomResourceDefinition
	require.NoError(t, yaml.Unmarshal(data, &crd))
	checked := false
	for _, version := range crd.Spec.Versions {
		if version.Name != "v2alpha2" {
			continue
		}
		checked = true
		status := version.Schema.OpenAPIV3Schema.Properties["status"]
		if status.XMapType != nil {
			require.NotEqual(t, "atomic", *status.XMapType, "status must allow independent writers")
		}
		conditions := status.Properties["schedulingConditions"]
		require.NotNil(t, conditions.XListType)
		require.Equal(t, "map", *conditions.XListType)
		require.Equal(t, []string{"nodePool"}, conditions.XListMapKeys)
		item := conditions.Items.Schema
		require.Contains(t, item.Required, "nodePool")
		require.NotNil(t, item.XMapType)
		require.Equal(t, "atomic", *item.XMapType)
		state := status.Properties["schedulingState"]
		require.NotNil(t, state.XMapType)
		require.Equal(t, "atomic", *state.XMapType)
	}
	require.True(t, checked, "served PodGroup schema must be checked")
}
