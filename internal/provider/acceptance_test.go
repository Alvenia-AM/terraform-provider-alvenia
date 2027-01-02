// SPDX-License-Identifier: EUPL-1.2

package provider

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alvenia-am/alvenia/api/client"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// The acceptance tests need the server test/acceptance/run.sh starts, and skip without TF_ACC.

// server is where test/acceptance/entrypoint.sh starts it, beside the tests.
const server = "http://127.0.0.1:8081"

var factories = map[string]func() (tfprotov6.ProviderServer, error){
	"alvenia": providerserver.NewProtocol6WithError(New("test")()),
}

// errorsOf writes the errors a function of the provider added.
func errorsOf(
	diags diag.Diagnostics,
) string {
	var b strings.Builder
	for _, e := range diags.Errors() {
		b.WriteString(e.Summary() + ": " + e.Detail() + "\n")
	}
	return b.String()
}

// unique is a name no other test uses, the tests sharing the organization default.
func unique() string {
	return "t" + acctest.RandStringFromCharSet(10, acctest.CharSetAlphaNum)
}

// signedIn is a client of the tested server with these credentials, apart from the provider.
func signedIn(
	t *testing.T,
	username string,
	password string,
) *client.ClientWithResponses {
	t.Helper()
	api, err := client.NewClientWithResponses(server+apiPath, client.WithRequestEditorFn(func(_ context.Context, r *http.Request) error {
		r.SetBasicAuth(username, password)
		return nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	return api
}

func admin(
	t *testing.T,
) *client.ClientWithResponses {
	t.Helper()
	return signedIn(t, os.Getenv("ALVENIA_USERNAME"), os.Getenv("ALVENIA_PASSWORD"))
}

// acceptance runs steps beside the other tests.
func acceptance(
	t *testing.T,
	steps ...resource.TestStep,
) {
	t.Helper()
	resource.ParallelTest(t, resource.TestCase{ProtoV6ProviderFactories: factories, Steps: steps})
}

// unchanged checks that a configuration already applied plans nothing.
func unchanged(
	config string,
) resource.TestStep {
	return resource.TestStep{
		Config:           config,
		ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
	}
}

// wrapped matches message as Terraform prints it: any blank may be a line break, with the border it draws.
func wrapped(
	message string,
) *regexp.Regexp {
	return regexp.MustCompile(strings.ReplaceAll(regexp.QuoteMeta(message), " ", `[\s|\x{2502}]+`))
}

func refused(
	config string,
	message string,
) resource.TestStep {
	return resource.TestStep{Config: config, ExpectError: wrapped(message)}
}

// done stops the test unless the server answered a call made apart from the provider with the status want.
func done(
	t *testing.T,
	action string,
	r response,
	err error,
	want int,
) {
	t.Helper()
	var diags diag.Diagnostics
	if !answered(&diags, action, r, err, want) {
		t.Fatal(errorsOf(diags))
	}
}

// recorder stands before the tested server and keeps the body of each change sent to it.
type recorder struct {
	*httptest.Server
	mu     sync.Mutex
	bodies []string
}

func record(
	t *testing.T,
) *recorder {
	t.Helper()
	target, err := url.Parse(server)
	if err != nil {
		t.Fatal(err)
	}
	forward := httputil.NewSingleHostReverseProxy(target)
	r := &recorder{}
	r.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method == http.MethodPut || req.Method == http.MethodPost {
			body, err := io.ReadAll(req.Body)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			r.mu.Lock()
			r.bodies = append(r.bodies, string(body))
			r.mu.Unlock()
			req.Body = io.NopCloser(bytes.NewReader(body))
		}
		forward.ServeHTTP(w, req)
	}))
	t.Cleanup(r.Close)
	return r
}

// last checks the latest change sent: whether it held text.
func (r *recorder) last(
	text string,
	want bool,
) resource.TestCheckFunc {
	return func(*terraform.State) error {
		r.mu.Lock()
		defer r.mu.Unlock()
		if len(r.bodies) == 0 {
			return errors.New("no change was sent")
		}
		if body := r.bodies[len(r.bodies)-1]; strings.Contains(body, text) != want {
			return fmt.Errorf("the last change holds %q: %v, want %v", text, !want, want)
		}
		return nil
	}
}

// absentFromState checks that a secret is nowhere in the state.
func absentFromState(
	secret string,
) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		if strings.Contains(s.String(), secret) {
			return errors.New("the state holds the secret")
		}
		return nil
	}
}

// clientCertificate makes a self-signed certificate fit to authenticate a client, and its private key, both in PEM.
func clientCertificate(
	t *testing.T,
	name string,
) (certificate string, key string) {
	t.Helper()
	private, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()),
		Subject:      pkix.Name{CommonName: name},
		NotAfter:     time.Now().Add(time.Hour),
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, private.Public(), private)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})), string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: encoded}))
}
