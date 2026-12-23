// Copyright 2025 NVIDIA CORPORATION
// SPDX-License-Identifier: Apache-2.0

package usagedb

import (
	"errors"
	"fmt"
	"net/url"
	"strings"

	monitoringv1 "github.com/prometheus-operator/prometheus-operator/pkg/apis/monitoring/v1"
	corev1 "k8s.io/api/core/v1"
)

// Auth references objects in the KAI namespace. Credential Secrets must carry
// the label kai.scheduler/usage-db-auth=true. BasicAuth and Authorization are mutually exclusive.
// +kubebuilder:object:generate=true
type Auth struct {
	BasicAuth     *monitoringv1.BasicAuth         `json:"basicAuth,omitempty"`
	Authorization *monitoringv1.SafeAuthorization `json:"authorization,omitempty"`
	TLS           *TLS                            `json:"tls,omitempty"`
}

// TLS configures server certificate verification.
// +kubebuilder:object:generate=true
type TLS struct {
	// CA replaces the system roots with a PEM bundle from a Secret or ConfigMap.
	CA *monitoringv1.SecretOrConfigMap `json:"ca,omitempty"`
}

// ValidateAuthURL checks the credential destination without exposing the URL in errors.
func ValidateAuthURL(address string) error {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
		return errors.New("usageDBConfig.auth requires an absolute https connectionString with a host and without userinfo")
	}
	return nil
}

// AuthorizationType defaults and validates an HTTP authentication scheme.
func AuthorizationType(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "Bearer", nil
	}
	if strings.EqualFold(value, "Basic") {
		return "", errors.New("use basicAuth instead of authorization.type Basic")
	}
	for _, r := range value {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("!#$%&'*+-.^_\x60|~", r)) {
			return "", errors.New("authorization.type must be an HTTP token")
		}
	}
	return value, nil
}

// Validate checks authentication before the operator supplies any connection defaults.
func (c *UsageDBConfig) Validate() error {
	if c == nil || c.Auth == nil {
		return nil
	}
	if c.ClientType != "prometheus" {
		return errors.New("usageDBConfig.auth requires clientType prometheus")
	}
	if c.ConnectionStringEnvVar != "" {
		return errors.New("usageDBConfig.auth cannot use connectionStringEnvVar")
	}
	if err := ValidateAuthURL(c.ConnectionString); err != nil {
		return err
	}
	a := c.Auth
	if a.BasicAuth != nil && a.Authorization != nil {
		return errors.New("basicAuth and authorization are mutually exclusive")
	}
	if b := a.BasicAuth; b != nil {
		if err := validateSelector("basicAuth.username", b.Username.Name, b.Username.Key, b.Username.Optional); err != nil {
			return err
		}
		if p := b.Password; p != (corev1.SecretKeySelector{}) {
			if err := validateSelector("basicAuth.password", p.Name, p.Key, p.Optional); err != nil {
				return err
			}
		}
	}
	if h := a.Authorization; h != nil {
		if _, err := AuthorizationType(h.Type); err != nil {
			return err
		}
		s := h.Credentials
		if s == nil {
			return errors.New("authorization.credentials is required")
		}
		if err := validateSelector("authorization.credentials", s.Name, s.Key, s.Optional); err != nil {
			return err
		}
	}
	return validateCA(a.TLS)
}

func validateCA(t *TLS) error {
	if t == nil || t.CA == nil {
		return nil
	}
	ca := t.CA
	if (ca.Secret == nil) == (ca.ConfigMap == nil) {
		return errors.New("tls.ca requires exactly one of secret and configMap")
	}
	if s := ca.Secret; s != nil {
		return validateSelector("tls.ca.secret", s.Name, s.Key, s.Optional)
	}
	m := ca.ConfigMap
	return validateSelector("tls.ca.configMap", m.Name, m.Key, m.Optional)
}

func validateSelector(field, name, key string, optional *bool) error {
	if name == "" || key == "" {
		return fmt.Errorf("%s requires both name and key", field)
	}
	if optional != nil && *optional {
		return fmt.Errorf("%s cannot be optional", field)
	}
	return nil
}
