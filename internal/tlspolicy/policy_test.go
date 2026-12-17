/*
Copyright 2021.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package tlspolicy

import (
	"context"
	"crypto/tls"
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	configv1 "github.com/openshift/api/config/v1"
)

type policyReader struct {
	client.Reader
	server *configv1.APIServer
}

func (r policyReader) Get(_ context.Context, _ client.ObjectKey, obj client.Object, _ ...client.GetOption) error {
	r.server.DeepCopyInto(obj.(*configv1.APIServer))
	return nil
}

func TestTLSPolicy(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "TLS policy")
}

var _ = Describe("TLS profile reload", func() {
	It("updates new handshakes while retaining the listener's client authentication", func(ctx SpecContext) {
		api := &configv1.APIServer{ObjectMeta: metav1.ObjectMeta{Name: "cluster"}}
		api.Spec.TLSSecurityProfile = &configv1.TLSSecurityProfile{Type: configv1.TLSProfileModernType}
		reader := policyReader{server: api}
		policy, err := Load(ctx, reader)
		Expect(err).NotTo(HaveOccurred())
		base := &tls.Config{GetConfigForClient: func(*tls.ClientHelloInfo) (*tls.Config, error) {
			return &tls.Config{MinVersion: tls.VersionTLS12, ClientAuth: tls.RequireAndVerifyClientCert}, nil
		}}
		policy.Configure(base)
		handshake := func() *tls.Config {
			cfg, err := base.GetConfigForClient(&tls.ClientHelloInfo{})
			Expect(err).NotTo(HaveOccurred())
			Expect(cfg.ClientAuth).To(Equal(tls.RequireAndVerifyClientCert))
			return cfg
		}
		refresh := func() error {
			return policy.refresh(ctx, reader)
		}
		Expect(handshake().MinVersion).To(Equal(uint16(tls.VersionTLS12)))
		api.Spec.TLSAdherence = configv1.TLSAdherencePolicyStrictAllComponents
		Expect(refresh()).To(Succeed())
		Expect(handshake().MinVersion).To(Equal(uint16(tls.VersionTLS13)))
		api.Spec.TLSSecurityProfile.Type = configv1.TLSProfileCustomType
		Expect(refresh()).To(HaveOccurred())
		Expect(handshake().MinVersion).To(Equal(uint16(tls.VersionTLS13)))
		api.Spec.TLSSecurityProfile.Custom = &configv1.CustomTLSProfile{TLSProfileSpec: configv1.TLSProfileSpec{
			MinTLSVersion: configv1.VersionTLS12,
			Ciphers:       []string{"ECDHE-RSA-AES128-GCM-SHA256"},
			Groups:        []configv1.TLSGroup{configv1.TLSGroupX25519MLKEM768, configv1.TLSGroupSecP256r1},
		}}
		Expect(refresh()).To(Succeed())
		Expect(handshake().CipherSuites).To(Equal([]uint16{tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256}))
		Expect(handshake().CurvePreferences).To(Equal([]tls.CurveID{tls.X25519MLKEM768, tls.CurveP256}))
		api.Spec.TLSAdherence = configv1.TLSAdherencePolicyLegacyAdheringComponentsOnly
		Expect(refresh()).To(Succeed())
		Expect(handshake().CurvePreferences).To(BeEmpty())
		api.Spec.TLSAdherence = "FuturePolicy"
		Expect(refresh()).To(Succeed())
		Expect(handshake().CurvePreferences).To(ContainElement(tls.X25519MLKEM768))
	})
})
