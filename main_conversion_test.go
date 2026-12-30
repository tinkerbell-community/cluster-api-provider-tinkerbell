/*
Copyright The Tinkerbell Authors.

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

package main

import (
	"os"
	"testing"
	"time"

	. "github.com/onsi/gomega" //nolint:revive // one day we will remove gomega
	rufiov1 "github.com/tinkerbell/tinkerbell/api/v1alpha1/bmc"
	tinkv1 "github.com/tinkerbell/tinkerbell/api/v1alpha1/tinkerbell"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"
	"sigs.k8s.io/controller-runtime/pkg/webhook"

	infrastructurev1beta1 "github.com/tinkerbell/cluster-api-provider-tinkerbell/api/v1beta1"
	infrastructurev1 "github.com/tinkerbell/cluster-api-provider-tinkerbell/api/v1beta2"
)

// installTemplate is a Tinkerbell v1alpha1 Template as CAPT's documentation had them. Its task
// and action names are not DNS labels, and its data is v1alpha1 data.
const installTemplate = `version: "0.1"
name: install
global_timeout: 6000
tasks:
  - name: "OS Installation"
    worker: "{{.device_1}}"
    volumes:
      - /dev:/dev
    actions:
      - name: "stream image"
        image: quay.io/tinkerbell/actions/image2disk:latest
        timeout: 600
        environment:
          DEST_DISK: {{ index .Hardware.Disks 0 }}
          FS_PARTITION: {{ formatPartition ( index .Hardware.Disks 0 ) 1 }}
      - name: "kexec"
        image: quay.io/tinkerbell/actions/kexec:latest
        timeout: 90
        pid: host
`

// otherWorkerTemplate has a task that runs on another machine than the one being provisioned,
// which a machine's tasks cannot say.
const otherWorkerTemplate = `version: "0.1"
name: install
tasks:
  - name: "install"
    worker: "{{.device_2}}"
    actions:
      - name: "a"
        image: alpine
        timeout: 60
`

// TestV1Beta1ThroughTheWebhooks writes v1beta1 objects with Tinkerbell v1alpha1 content to an API
// server that converts and validates them with the manager's own webhooks, and reads them back
// in both versions. It checks what the unit tests of the conversion cannot: that what a v1beta1
// write converts to is accepted by the v1beta2 CRD's schema and rules. It needs envtest's
// binaries (KUBEBUILDER_ASSETS), and is skipped without them.
func TestV1Beta1ThroughTheWebhooks(t *testing.T) {
	t.Parallel()

	if os.Getenv("KUBEBUILDER_ASSETS") == "" {
		t.Skip("set KUBEBUILDER_ASSETS to run the conversion webhooks behind an API server")
	}

	g := NewWithT(t)
	ctx := t.Context()

	env := &envtest.Environment{
		CRDDirectoryPaths:     []string{"config/crd/bases"},
		ErrorIfCRDPathMissing: true,
		WebhookInstallOptions: envtest.WebhookInstallOptions{
			Paths: []string{"config/webhook/manifests.yaml"},
			// CAPT's converters are registered with the webhook server, not methods of its types.
			IgnoreSchemeConvertible: true,
		},
	}

	cfg, err := env.Start()
	g.Expect(err).NotTo(HaveOccurred())

	t.Cleanup(func() {
		if err := env.Stop(); err != nil {
			t.Logf("stopping envtest: %v", err)
		}
	})

	scheme, err := newScheme()
	g.Expect(err).NotTo(HaveOccurred())

	mgr, err := ctrl.NewManager(cfg, ctrl.Options{
		Scheme:  scheme,
		Metrics: metricsserver.Options{BindAddress: "0"},
		WebhookServer: webhook.NewServer(webhook.Options{
			Host:    env.WebhookInstallOptions.LocalServingHost,
			Port:    env.WebhookInstallOptions.LocalServingPort,
			CertDir: env.WebhookInstallOptions.LocalServingCertDir,
		}),
	})
	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(setupWebhooks(mgr)).To(Succeed())

	go func() {
		if err := mgr.Start(ctx); err != nil {
			t.Errorf("running the manager: %v", err)
		}
	}()

	c, err := client.New(cfg, client.Options{Scheme: scheme})
	g.Expect(err).NotTo(HaveOccurred())

	meta := func(name string) metav1.ObjectMeta {
		return metav1.ObjectMeta{Name: name, Namespace: metav1.NamespaceDefault}
	}

	// The first write also waits for the webhook server.
	template := &infrastructurev1beta1.TinkerbellMachineTemplate{ObjectMeta: meta("workers")}
	template.Spec.Template.Spec.TemplateOverride = installTemplate
	template.Spec.Template.Spec.BootOptions = infrastructurev1beta1.BootOptions{
		BootMode: tinkv1.BootModeCustomboot,
		CustombootConfig: tinkv1.CustombootConfig{
			PreparingActions: []rufiov1.Action{
				{PowerAction: ptr.To(rufiov1.PowerHardOff)},
				{VirtualMediaAction: &rufiov1.VirtualMediaAction{MediaURL: "http://example.com/a.iso", Kind: rufiov1.VirtualMediaCD}},
				// A one-time boot device has no v1beta2 form of its own: it becomes a boot device
				// operation, and reads back through v1beta1 as it was written.
				{OneTimeBootDeviceAction: &rufiov1.OneTimeBootDeviceAction{Devices: []rufiov1.BootDevice{rufiov1.CDROM}, EFIBoot: true}},
				{SecureBoot: &rufiov1.SecureBootAction{AllowCustomKeys: ptr.To(true)}},
				{PowerAction: ptr.To(rufiov1.PowerOn)},
			},
		},
	}

	g.Eventually(func() error {
		return c.Create(ctx, template.DeepCopy())
	}, time.Minute, 500*time.Millisecond).Should(Succeed())

	t.Run("a template becomes tasks", func(t *testing.T) {
		g := NewWithT(t)

		hub := &infrastructurev1.TinkerbellMachineTemplate{}
		g.Expect(c.Get(ctx, client.ObjectKeyFromObject(template), hub)).To(Succeed())

		tasks := hub.Spec.Template.Spec.Tasks
		g.Expect(tasks).To(HaveLen(1))
		g.Expect(tasks[0].Name).To(Equal("os-installation"))
		g.Expect(tasks[0].TaskInline).NotTo(BeNil())
		g.Expect(tasks[0].TaskInline.Actions).To(HaveLen(2))
		g.Expect(tasks[0].TaskInline.Actions[0].Env).To(HaveKeyWithValue("DEST_DISK", "{{(index .hardware.spec.storageDevices 0).name}}"))
		g.Expect(hub.Annotations).NotTo(HaveKey(infrastructurev1.AnnotationNotTranslated))

		boot := hub.Spec.Template.Spec.BootOptions
		g.Expect(boot.BootMode).To(Equal(infrastructurev1.BootModeCustomboot))
		g.Expect(boot.Customboot).NotTo(BeNil())
		g.Expect(boot.Customboot.PreOperations).To(HaveLen(5))
		g.Expect(boot.Customboot.PreOperations[2].BootDevice).To(Equal(&infrastructurev1.BMCBootDeviceConfig{Name: "cdrom", EFIBoot: true}))
		g.Expect(boot.Customboot.PreOperations[3].SecureBoot).To(Equal(&infrastructurev1.BMCSecureBootOperation{
			Policy: infrastructurev1.SecureBootPolicyCustom,
		}))

		// Read back through v1beta1, it is what was written.
		spoke := &infrastructurev1beta1.TinkerbellMachineTemplate{}
		g.Expect(c.Get(ctx, client.ObjectKeyFromObject(template), spoke)).To(Succeed())
		g.Expect(spoke.Spec.Template.Spec.TemplateOverride).To(Equal(installTemplate))
		g.Expect(spoke.Spec.Template.Spec.BootOptions).To(Equal(template.Spec.Template.Spec.BootOptions))
	})

	t.Run("a machine with a template and the iso boot mode", func(t *testing.T) {
		g := NewWithT(t)

		machine := &infrastructurev1beta1.TinkerbellMachine{ObjectMeta: meta("machine")}
		machine.Spec.TemplateOverride = installTemplate
		machine.Spec.BootOptions = infrastructurev1beta1.BootOptions{BootMode: tinkv1.BootModeISO, ISOURL: "http://example.com/hook.iso"}
		g.Expect(c.Create(ctx, machine)).To(Succeed())

		hub := &infrastructurev1.TinkerbellMachine{}
		g.Expect(c.Get(ctx, client.ObjectKeyFromObject(machine), hub)).To(Succeed())
		g.Expect(hub.Spec.Tasks).To(HaveLen(1))
		g.Expect(hub.Spec.BootOptions).To(Equal(infrastructurev1.BootOptions{
			BootMode: infrastructurev1.BootModeIsoboot, ISOURL: "http://example.com/hook.iso",
		}))

		// An update through v1beta2, as the controllers make them, keeps what v1beta1 reads.
		hub.Labels = map[string]string{"touched": "true"}
		g.Expect(c.Update(ctx, hub)).To(Succeed())

		spoke := &infrastructurev1beta1.TinkerbellMachine{}
		g.Expect(c.Get(ctx, client.ObjectKeyFromObject(machine), spoke)).To(Succeed())
		g.Expect(spoke.Spec.TemplateOverride).To(Equal(installTemplate))
		g.Expect(spoke.Spec.BootOptions.BootMode).To(Equal(tinkv1.BootModeISO))
	})

	t.Run("a template with no v1alpha2 form is rejected with the reason", func(t *testing.T) {
		g := NewWithT(t)

		machine := &infrastructurev1beta1.TinkerbellMachine{ObjectMeta: meta("other-worker")}
		machine.Spec.TemplateOverride = otherWorkerTemplate

		err := c.Create(ctx, machine)
		g.Expect(err).To(MatchError(And(
			ContainSubstring("spec.templateOverride"),
			ContainSubstring(`runs on worker "{{.device_2}}"`),
		)))
	})

	t.Run("a cluster's template reference becomes an annotation", func(t *testing.T) {
		g := NewWithT(t)

		cluster := &infrastructurev1beta1.TinkerbellCluster{ObjectMeta: meta("cluster")}
		cluster.Spec.TemplateOverrideRef = &infrastructurev1beta1.ObjectRef{Name: "install", Namespace: "tink"}
		g.Expect(c.Create(ctx, cluster)).To(Succeed())

		hub := &infrastructurev1.TinkerbellCluster{}
		g.Expect(c.Get(ctx, client.ObjectKeyFromObject(cluster), hub)).To(Succeed())
		g.Expect(hub.Annotations).To(HaveKeyWithValue(infrastructurev1.AnnotationTemplateRef, "tink/install"))
		g.Expect(hub.Spec.Tasks).To(BeEmpty())

		spoke := &infrastructurev1beta1.TinkerbellCluster{}
		g.Expect(c.Get(ctx, client.ObjectKeyFromObject(cluster), spoke)).To(Succeed())
		g.Expect(spoke.Spec.TemplateOverrideRef).To(Equal(cluster.Spec.TemplateOverrideRef))

		// Tasks written through v1beta2 win over the reference, and both stay.
		hub.Spec.Tasks = []infrastructurev1.MachineTask{{Name: "install", TaskRef: &infrastructurev1.TaskRef{Name: "install"}}}
		g.Expect(c.Update(ctx, hub)).To(Succeed())

		g.Expect(c.Get(ctx, client.ObjectKeyFromObject(cluster), spoke)).To(Succeed())
		g.Expect(spoke.Spec.TemplateOverrideRef).To(Equal(cluster.Spec.TemplateOverrideRef))

		spoke.Labels = map[string]string{"touched": "true"}
		g.Expect(c.Update(ctx, spoke)).To(Succeed())

		g.Expect(c.Get(ctx, client.ObjectKeyFromObject(cluster), hub)).To(Succeed())
		g.Expect(hub.Spec.Tasks).To(HaveLen(1), "a v1beta1 write keeps the tasks v1beta1 has no field for")
		g.Expect(hub.Annotations).To(HaveKeyWithValue(infrastructurev1.AnnotationTemplateRef, "tink/install"))
	})
}
