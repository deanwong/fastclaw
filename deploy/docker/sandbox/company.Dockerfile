# fastclaw-agent-sandbox — runtime image for the agent's general-purpose
# exec sandbox.
#
# This variant targets the company's CentOS 7.9-based internal image:
# Python comes from the base image, Node is installed from a local tarball,
# and common agent tools are installed via yum. Browser/camoufox dependencies
# are intentionally omitted.

FROM repo-dev.company/public/python:3.12

ENV NODE_VERSION=24.14.0 \
    NPM_CONFIG_REGISTRY=http://npm.company/ \
    PIP_NO_CACHE_DIR=1 \
    PIP_DISABLE_PIP_VERSION_CHECK=1

COPY node-v24.14.0-linux-x64.tar.gz /tmp/node-v24.14.0-linux-x64.tar.gz
COPY ripgrep-14.1.1-x86_64-unknown-linux-musl.tar.gz /tmp/ripgrep-14.1.1-x86_64-unknown-linux-musl.tar.gz

# Common agent-facing tools:
# - bash/curl/grep/findutils/tree: shell + discovery primitives
# - git/jq/less/procps-ng/tmux: repo and process inspection helpers
# - rg: installed from the local ripgrep release tarball
RUN yum makecache \
 && yum install -y \
        bash \
        ca-certificates \
        curl \
        file \
        findutils \
        git \
        grep \
        gzip \
        jq \
        less \
        procps-ng \
        tar \
        tmux \
        tree \
        unzip \
        which \
 && tar -xzf /tmp/node-v24.14.0-linux-x64.tar.gz -C /usr/local --strip-components=1 --no-same-owner \
 && rm -f /tmp/node-v24.14.0-linux-x64.tar.gz \
 && tar -xzf /tmp/ripgrep-14.1.1-x86_64-unknown-linux-musl.tar.gz -C /tmp \
 && cp /tmp/ripgrep-14.1.1-x86_64-unknown-linux-musl/rg /usr/local/bin/rg \
 && chmod +x /usr/local/bin/rg \
 && rm -rf /tmp/ripgrep-14.1.1-x86_64-unknown-linux-musl /tmp/ripgrep-14.1.1-x86_64-unknown-linux-musl.tar.gz \
 && node --version \
 && npm --version \
 && npm config set registry "${NPM_CONFIG_REGISTRY}" \
 && rg --version \
 && python -m pip install --no-cache-dir \
        requests==2.34.2 \
        uv \
 && yum clean all \
 && rm -rf /var/cache/yum

WORKDIR /workspace
