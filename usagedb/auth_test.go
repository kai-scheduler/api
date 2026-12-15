// Copyright 2025 NVIDIA CORPORATION
// SPDX-License-Identifier: Apache-2.0

package usagedb_test

import (
	"reflect"
	"testing"
	"time"

	monitoring "github.com/prometheus-operator/prometheus-operator/pkg/apis/monitoring/v1"
	"github.com/stretchr/testify/require"
	core "k8s.io/api/core/v1"
	"k8s.io/utils/ptr"

	kai "github.com/kai-scheduler/api/kai/v1"
	db "github.com/kai-scheduler/api/usagedb"
)

func TestValidate(t *testing.T) {
	s := core.SecretKeySelector{LocalObjectReference: core.LocalObjectReference{Name: "auth"}, Key: "token"}
	cm := &core.ConfigMapKeySelector{LocalObjectReference: s.LocalObjectReference, Key: "ca"}
	b := &monitoring.BasicAuth{Username: s}
	h := &monitoring.SafeAuthorization{Credentials: &s}
	tls := &db.TLS{CA: &monitoring.SecretOrConfigMap{ConfigMap: cm}}
	cfg := db.UsageDBConfig{ClientType: "prometheus", ConnectionString: "https://metrics:9090/path"}
	for _, auth := range []*db.Auth{nil, {BasicAuth: b}, {Authorization: h, TLS: tls}, {TLS: tls}, {TLS: &db.TLS{CA: &monitoring.SecretOrConfigMap{Secret: &s}}}} {
		cfg.Auth = auth
		require.NoError(t, cfg.Validate())
	}
	for name, a := range map[string]db.Auth{
		"both":           {BasicAuth: b, Authorization: h},
		"username":       {BasicAuth: &monitoring.BasicAuth{}},
		"password":       {BasicAuth: &monitoring.BasicAuth{Username: s, Password: core.SecretKeySelector{Key: "p"}}},
		"credentials":    {Authorization: &monitoring.SafeAuthorization{}},
		"missing key":    {Authorization: &monitoring.SafeAuthorization{Credentials: &core.SecretKeySelector{LocalObjectReference: s.LocalObjectReference}}},
		"basic":          {Authorization: &monitoring.SafeAuthorization{Type: " bASic ", Credentials: &s}},
		"invalid scheme": {Authorization: &monitoring.SafeAuthorization{Type: "two words", Credentials: &s}},
		"two CAs":        {TLS: &db.TLS{CA: &monitoring.SecretOrConfigMap{Secret: &s, ConfigMap: cm}}},
		"no CA source":   {TLS: &db.TLS{CA: &monitoring.SecretOrConfigMap{}}},
	} {
		cfg.Auth = &a
		require.Error(t, cfg.Validate(), name)
	}
	cfg.Auth = &db.Auth{Authorization: h}
	s.Optional = ptr.To(true)
	require.Error(t, cfg.Validate())
	s.Optional = ptr.To(false)
	require.NoError(t, cfg.Validate())
	cfg.ClientType = "fake"
	require.Error(t, cfg.Validate())
	cfg.ClientType = "prometheus"
	cfg.ConnectionStringEnvVar = "URL"
	require.Error(t, cfg.Validate())
	cfg.ConnectionStringEnvVar = ""
	for _, address := range []string{"", "http://metrics", "https://token@metrics", "https:opaque", "https://:443", "https://token@metrics:bad"} {
		cfg.ConnectionString = address
		err := cfg.Validate()
		require.Error(t, err)
		require.NotContains(t, err.Error(), "token")
	}
	scheme, err := db.AuthorizationType("")
	require.NoError(t, err)
	require.Equal(t, "Bearer", scheme)
}

func TestUsageDBDeepCopy(t *testing.T) {
	cfg := &db.UsageDBConfig{}
	fill(t, reflect.ValueOf(cfg).Elem())
	shard := &kai.SchedulingShardSpec{UsageDBConfig: cfg}
	for _, copy := range []*db.UsageDBConfig{cfg.DeepCopy(), shard.DeepCopy().UsageDBConfig} {
		require.Equal(t, cfg, copy)
		checkIndependent(t, reflect.ValueOf(cfg), reflect.ValueOf(copy))
	}
}

// Populate every field, including mutually exclusive options, so an omitted copy is visible.
func fill(t *testing.T, v reflect.Value) {
	if v.Type() == reflect.TypeOf(time.Time{}) {
		v.Set(reflect.ValueOf(time.Unix(1, 0).UTC()))
		return
	}
	switch v.Kind() {
	case reflect.Pointer:
		v.Set(reflect.New(v.Type().Elem()))
		fill(t, v.Elem())
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			fill(t, v.Field(i))
		}
	case reflect.String:
		v.SetString("value")
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Int64:
		v.SetInt(1)
	case reflect.Map:
		v.Set(reflect.ValueOf(map[string]string{"key": "value"}))
	default:
		t.Fatalf("add test value for %v", v.Type())
	}
}

func checkIndependent(t *testing.T, a, b reflect.Value) {
	switch a.Kind() {
	case reflect.Map, reflect.Pointer:
		if a.IsNil() {
			return
		}
		require.NotEqual(t, a.Pointer(), b.Pointer(), a.Type().String())
		if a.Kind() == reflect.Pointer {
			checkIndependent(t, a.Elem(), b.Elem())
		}
	case reflect.Struct:
		for i := 0; i < a.NumField(); i++ {
			checkIndependent(t, a.Field(i), b.Field(i))
		}
	}
}
