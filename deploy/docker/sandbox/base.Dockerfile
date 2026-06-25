FROM python:3.12.13-slim


LABEL purpose="agent-sandbox-base"


ENV DEBIAN_FRONTEND=noninteractive


#######################################
# Common tools
#######################################

RUN apt-get update && apt-get install -y --no-install-recommends \
    bash \
    curl \
    wget \
    git \
    ca-certificates \
    ripgrep \
    tree \
    findutils \
    grep \
    sed \
    gawk \
    jq \
    fontconfig \
    fonts-dejavu-core \
    fonts-noto-cjk \
    fonts-noto-color-emoji \
    fonts-wqy-microhei \
    unzip \
    zip \
    less \
    vim-tiny \
    tmux \
    procps \
    openssh-client \
    xz-utils \
    build-essential \
    && fc-cache -f -v \
    && rm -rf /var/lib/apt/lists/*


#######################################
# Node.js 24.14.0
#######################################

ENV NODE_VERSION=24.14.0

RUN curl -fsSL https://nodejs.org/dist/v${NODE_VERSION}/node-v${NODE_VERSION}-linux-x64.tar.xz \
    -o /tmp/node.tar.xz \
    && tar -xJf /tmp/node.tar.xz -C /usr/local --strip-components=1 \
    && rm /tmp/node.tar.xz


#######################################
# Validate runtime
#######################################

RUN python --version \
    && pip --version \
    && node --version \
    && npm --version


#######################################
# Upgrade npm
#######################################

RUN npm install -g npm@11.17.0


CMD ["/bin/bash"]
