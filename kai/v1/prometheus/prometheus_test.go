// Copyright 2026 NVIDIA CORPORATION
// SPDX-License-Identifier: Apache-2.0

package prometheus

import (
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"k8s.io/utils/ptr"
)

func TestPrometheus(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Prometheus Suite")
}

var _ = Describe("SetDefaultsWhereNeeded", func() {
	DescribeTable("serviceMonitor.enabled",
		func(prometheus *Prometheus, expected bool) {
			prometheus.SetDefaultsWhereNeeded()
			Expect(prometheus.ServiceMonitor.Enabled).To(Equal(ptr.To(expected)))
		},
		Entry("prometheus not configured", &Prometheus{}, false),
		Entry("prometheus disabled", &Prometheus{Enabled: ptr.To(false)}, false),
		Entry("prometheus enabled", &Prometheus{Enabled: ptr.To(true)}, true),
		Entry("prometheus enabled, other service monitor fields set",
			&Prometheus{Enabled: ptr.To(true), ServiceMonitor: &ServiceMonitor{Interval: ptr.To("1m")}}, true),
		Entry("prometheus disabled, service monitors enabled",
			&Prometheus{Enabled: ptr.To(false), ServiceMonitor: &ServiceMonitor{Enabled: ptr.To(true)}}, true),
		Entry("prometheus enabled, service monitors disabled",
			&Prometheus{Enabled: ptr.To(true), ServiceMonitor: &ServiceMonitor{Enabled: ptr.To(false)}}, false),
	)
})
