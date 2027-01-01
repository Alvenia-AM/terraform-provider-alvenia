# SPDX-License-Identifier: EUPL-1.2
# Runs the acceptance tests: the Alvenia server of the version whose client the provider uses, Terraform and OpenTofu.
FROM hashicorp/terraform:1.17.3@sha256:6d6999dfef9c3b8c2e2b34bd13cd8c5f856b17565933d505c62add4893891a0f AS terraform

FROM ghcr.io/opentofu/opentofu:1.13-minimal@sha256:4a7279de70791ed245ae136f5434632a18b34443549557d806fde49124806368 AS opentofu

FROM golang:1.27@sha256:3e9fdd830830e9c6005d172aefd8a14aa1fd193c9975c6cb244b7810173f6d1a
COPY --from=terraform /bin/terraform /usr/local/bin/terraform
COPY --from=opentofu /usr/local/bin/tofu /usr/local/bin/tofu
RUN useradd --uid 1000 --create-home tester
WORKDIR /server
COPY go.mod go.sum ./
# From here on, so the caches of Go, and the volumes made from them, belong to this user.
USER 1000:1000
ENV PATH="/home/tester/bin:${PATH}"
RUN GOBIN=/home/tester/bin go install "github.com/alvenia-am/alvenia/cmd/alvenia@$(go list -m -f '{{.Version}}' github.com/alvenia-am/alvenia)"
WORKDIR /src
ENTRYPOINT ["/src/test/acceptance/entrypoint.sh"]
