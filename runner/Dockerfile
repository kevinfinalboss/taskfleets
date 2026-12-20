# taskfleets-runner: the default image for inline runbook scripts.
# Ships sh, bash, kubectl, curl and jq, and runs as a non-root user.
FROM alpine:3.25

ARG KUBECTL_VERSION=v1.36.8
ARG TARGETARCH=amd64

RUN apk add --no-cache bash curl jq ca-certificates \
 && curl -fsSLo /usr/local/bin/kubectl "https://dl.k8s.io/release/${KUBECTL_VERSION}/bin/linux/${TARGETARCH}/kubectl" \
 && curl -fsSLo /tmp/kubectl.sha256 "https://dl.k8s.io/release/${KUBECTL_VERSION}/bin/linux/${TARGETARCH}/kubectl.sha256" \
 && echo "$(cat /tmp/kubectl.sha256)  /usr/local/bin/kubectl" | sha256sum -c - \
 && chmod +x /usr/local/bin/kubectl \
 && rm /tmp/kubectl.sha256 \
 && adduser -D -u 65532 runner

USER 65532
WORKDIR /home/runner
