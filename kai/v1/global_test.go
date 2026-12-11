// Copyright 2025 NVIDIA CORPORATION
// SPDX-License-Identifier: Apache-2.0

package v1

import (
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	v1 "k8s.io/api/core/v1"
	"k8s.io/utils/ptr"
)

func TestGlobalConfig(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "GlobalConfig Suite")
}

var _ = Describe("SetDefaultWhereNeeded", func() {
	var globalConfig *GlobalConfig

	BeforeEach(func() {
		globalConfig = &GlobalConfig{}
	})

	Context("security context", func() {
		It("should default to what the restricted Pod Security profile requires", func() {
			globalConfig.SetDefaultWhereNeeded()
			securityContext := globalConfig.GetSecurityContext()
			Expect(securityContext.AllowPrivilegeEscalation).To(Equal(ptr.To(false)))
			Expect(securityContext.RunAsNonRoot).To(Equal(ptr.To(true)))
			Expect(securityContext.Capabilities.Drop).To(Equal([]v1.Capability{"ALL"}))
			Expect(securityContext.SeccompProfile).To(Equal(&v1.SeccompProfile{Type: v1.SeccompProfileTypeRuntimeDefault}))
		})

		It("should keep a configured drop list and seccomp profile", func() {
			localhostProfile := "profiles/kai.json"
			globalConfig.SecurityContext = &v1.SecurityContext{
				Capabilities: &v1.Capabilities{Drop: []v1.Capability{"NET_RAW"}},
				SeccompProfile: &v1.SeccompProfile{
					Type: v1.SeccompProfileTypeLocalhost, LocalhostProfile: &localhostProfile,
				},
			}
			globalConfig.SetDefaultWhereNeeded()
			Expect(globalConfig.SecurityContext.Capabilities.Drop).To(Equal([]v1.Capability{"NET_RAW"}))
			Expect(globalConfig.SecurityContext.SeccompProfile).To(Equal(&v1.SeccompProfile{
				Type: v1.SeccompProfileTypeLocalhost, LocalhostProfile: &localhostProfile,
			}))
		})

		It("should not set a security context on OpenShift", func() {
			globalConfig.Openshift = ptr.To(true)
			globalConfig.SetDefaultWhereNeeded()
			Expect(globalConfig.GetSecurityContext()).To(BeNil())
		})
	})

	Context("deprecated ImagePullSecret migration", func() {
		It("should merge deprecated ImagePullSecret into ImagePullSecrets", func() {
			secret := "legacy-secret"
			globalConfig.ImagePullSecret = &secret
			globalConfig.SetDefaultWhereNeeded()
			Expect(globalConfig.ImagePullSecrets).To(ContainElement("legacy-secret"))
			Expect(globalConfig.ImagePullSecret).To(BeNil())
		})

		It("should not duplicate when ImagePullSecret already exists in ImagePullSecrets", func() {
			secret := "secret1"
			globalConfig.ImagePullSecret = &secret
			globalConfig.ImagePullSecrets = []string{"secret1", "secret2"}
			globalConfig.SetDefaultWhereNeeded()
			Expect(globalConfig.ImagePullSecrets).To(Equal([]string{"secret1", "secret2"}))
			Expect(globalConfig.ImagePullSecret).To(BeNil())
		})

		It("should append unique deprecated secret to existing list", func() {
			secret := "secret3"
			globalConfig.ImagePullSecret = &secret
			globalConfig.ImagePullSecrets = []string{"secret1", "secret2"}
			globalConfig.SetDefaultWhereNeeded()
			Expect(globalConfig.ImagePullSecrets).To(Equal([]string{"secret1", "secret2", "secret3"}))
			Expect(globalConfig.ImagePullSecret).To(BeNil())
		})
	})
})
