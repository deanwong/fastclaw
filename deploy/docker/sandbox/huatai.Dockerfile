 FROM gru-sandbox-base:v1

  #######################################
  # Package registries, runtime-overridable
  #######################################

  ENV PIP_INDEX_URL=http://repo.htzq.htsc.com.cn/repository/htscpypi/simple/ \
      UV_INDEX_URL=http://repo.htzq.htsc.com.cn/repository/htscpypi/simple/ \
      PIP_TRUSTED_HOST=repo.htzq.htsc.com.cn \
      PIP_DISABLE_PIP_VERSION_CHECK=1 \
      NPM_CONFIG_USERCONFIG=/etc/sandbox/npmrc-public \
      NPM_REGISTRY_URL=http://npm.htsc/ \
      NPM_REGISTRY_HOST=npm.htsc \
      HOME=/tmp/crew-home \
      PIP_CACHE_DIR=/tmp/crew-home/.cache/pip \
      UV_CACHE_DIR=/tmp/crew-home/.cache/uv \
      npm_config_cache=/tmp/crew-home/.npm \
      NPM_CONFIG_PREFIX=/tmp/crew-home/.npm-global \
      PATH=/tmp/crew-home/.npm-global/bin:$PATH

  RUN mkdir -p /etc/sandbox \
      && printf '%s\n' \
          'registry=${NPM_REGISTRY_URL}' \
          > /etc/sandbox/npmrc-public \
      && printf '%s\n' \
          'registry=${NPM_REGISTRY_URL}' \
          '//${NPM_REGISTRY_HOST}/:_auth=${NPM_AUTH}' \
          > /etc/sandbox/npmrc-auth \
      && chmod 0644 /etc/sandbox/npmrc-public /etc/sandbox/npmrc-auth

  #######################################
  # Preinstall SDKs as root into system paths
  #######################################

  RUN python -m pip install --no-cache-dir \
          requests==2.34.2 \
          uv \
          agentos_auth_sdk \
      && npm install -g @ht/agentos-auth-sdk \
                  @ht/htskill@1.1.4

  #######################################
  # Runtime HOME/cache for arbitrary --user UID:GID
  #######################################

  RUN mkdir -p /tmp/crew-home /workspace \
      && chmod 1777 /tmp/crew-home /workspace