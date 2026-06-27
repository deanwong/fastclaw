# fastclaw-agent-full-sandbox
#
# General-purpose, batteries-included sandbox image for an agent used in
# office, data, document, and coding workflows. It intentionally starts from
# the same base family and Node version as base.Dockerfile, then adds common
# productivity, document-processing, data-analysis, and development tooling.
#
# Size notes:
# - Use slim Debian, --no-install-recommends, pip --no-cache-dir/--no-compile,
#   and npm cache cleanup.
# - Browser engines, Go/Rust toolchains, and full R distributions are omitted
#   by default because they add large weight and are easy to layer in a
#   specialized derivative image.

FROM python:3.12.13-slim

ARG TARGETARCH
ARG NODE_VERSION=24.14.0
ARG NPM_VERSION=11.17.0
ARG TUNA_APT_MIRROR=https://mirrors.tuna.tsinghua.edu.cn
ARG TUNA_PYPI_INDEX=https://mirrors.tuna.tsinghua.edu.cn/pypi/web/simple
ARG TUNA_NODE_MIRROR=https://mirrors.tuna.tsinghua.edu.cn/nodejs-release
ARG NODE_FALLBACK_MIRROR=https://nodejs.org/dist
ARG NPM_REGISTRY=https://registry.npmmirror.com

ENV DEBIAN_FRONTEND=noninteractive \
    LANG=C.UTF-8 \
    LC_ALL=C.UTF-8 \
    PYTHONUNBUFFERED=1 \
    PYTHONDONTWRITEBYTECODE=1 \
    PIP_NO_CACHE_DIR=1 \
    PIP_DISABLE_PIP_VERSION_CHECK=1 \
    PIP_NO_COMPILE=1 \
    PIP_ROOT_USER_ACTION=ignore \
    PIP_INDEX_URL=https://mirrors.tuna.tsinghua.edu.cn/pypi/web/simple \
    UV_INDEX_URL=https://mirrors.tuna.tsinghua.edu.cn/pypi/web/simple \
    NPM_CONFIG_AUDIT=false \
    NPM_CONFIG_FUND=false \
    NPM_CONFIG_REGISTRY=https://registry.npmmirror.com \
    NPM_CONFIG_UPDATE_NOTIFIER=false \
    NODE_PATH=/usr/local/lib/node_modules

#######################################
# China mirrors for package managers
#######################################

# TUNA provides Debian, PyPI, and Node.js release mirrors. It does not expose a
# supported npm registry mirror, so npm uses npmmirror. TUNA's Node.js mirror
# can lag behind upstream releases; the Node install step tries TUNA first and
# falls back to the official Node.js release host only if the requested version
# is missing from TUNA.
RUN set -eux; \
    if [ -f /etc/apt/sources.list.d/debian.sources ]; then \
        sed -i \
            -e "s|http://deb.debian.org/debian|${TUNA_APT_MIRROR}/debian|g" \
            -e "s|https://deb.debian.org/debian|${TUNA_APT_MIRROR}/debian|g" \
            -e "s|http://security.debian.org/debian-security|${TUNA_APT_MIRROR}/debian-security|g" \
            -e "s|https://security.debian.org/debian-security|${TUNA_APT_MIRROR}/debian-security|g" \
            -e "s|http://deb.debian.org/debian-security|${TUNA_APT_MIRROR}/debian-security|g" \
            -e "s|https://deb.debian.org/debian-security|${TUNA_APT_MIRROR}/debian-security|g" \
            /etc/apt/sources.list.d/debian.sources; \
    fi; \
    if [ -f /etc/apt/sources.list ]; then \
        sed -i \
            -e "s|http://deb.debian.org/debian|${TUNA_APT_MIRROR}/debian|g" \
            -e "s|https://deb.debian.org/debian|${TUNA_APT_MIRROR}/debian|g" \
            -e "s|http://security.debian.org/debian-security|${TUNA_APT_MIRROR}/debian-security|g" \
            -e "s|https://security.debian.org/debian-security|${TUNA_APT_MIRROR}/debian-security|g" \
            -e "s|http://deb.debian.org/debian-security|${TUNA_APT_MIRROR}/debian-security|g" \
            -e "s|https://deb.debian.org/debian-security|${TUNA_APT_MIRROR}/debian-security|g" \
            /etc/apt/sources.list; \
    fi; \
    printf 'Acquire::http::Pipeline-Depth "0";\n' > /etc/apt/apt.conf.d/99nopipelining; \
    python -m pip config set global.index-url "${TUNA_PYPI_INDEX}"

#######################################
# System, document, font, and build tools
#######################################

# Local database policy: include SQLite and DuckDB-friendly native libraries,
# but intentionally omit remote database clients such as psql/mysql/mariadb.
# Real egress control still belongs to the sandbox runtime/network layer.
RUN apt-get update \
    && apt-get install -y --no-install-recommends \
        bash \
        bc \
        bzip2 \
        ca-certificates \
        curl \
        dnsutils \
        file \
        findutils \
        fontconfig \
        fonts-dejavu-core \
        fonts-ipafont-gothic \
        fonts-ipafont-mincho \
        fonts-liberation2 \
        fonts-noto-cjk \
        fonts-noto-color-emoji \
        fonts-noto-core \
        fonts-wqy-microhei \
        fonts-wqy-zenhei \
        gawk \
        git \
        git-lfs \
        grep \
        gzip \
        iproute2 \
        iputils-ping \
        jq \
        less \
        lz4 \
        moreutils \
        nano \
        netcat-openbsd \
        openssh-client \
        p7zip-full \
        parallel \
        procps \
        ripgrep \
        rsync \
        sed \
        shellcheck \
        sqlite3 \
        tar \
        tmux \
        tree \
        unzip \
        vim-tiny \
        wget \
        xz-utils \
        zip \
        zstd \
        build-essential \
        cmake \
        gdb \
        libc6 \
        libc6-dev \
        libffi-dev \
        libgomp1 \
        libmagic1 \
        libsqlite3-dev \
        libssl-dev \
        libstdc++6 \
        linux-libc-dev \
        make \
        pkg-config \
        default-jre-headless \
        ghostscript \
        imagemagick \
        libcairo2 \
        libpango-1.0-0 \
        libpangoft2-1.0-0 \
        libreoffice-calc \
        libreoffice-draw \
        libreoffice-impress \
        libreoffice-writer \
        librsvg2-bin \
        odt2txt \
        pandoc \
        poppler-utils \
        qpdf \
        tesseract-ocr \
        tesseract-ocr-chi-sim \
        tesseract-ocr-chi-tra \
        tesseract-ocr-eng \
        tesseract-ocr-jpn \
        xmlstarlet \
    && fc-cache -f \
    && apt-get clean \
    && rm -rf /var/lib/apt/lists/* /tmp/* /var/tmp/*

#######################################
# Node.js
#######################################

RUN set -eux; \
    case "${TARGETARCH:-amd64}" in \
        amd64) node_arch="x64" ;; \
        arm64) node_arch="arm64" ;; \
        *) echo "Unsupported TARGETARCH: ${TARGETARCH}" >&2; exit 1 ;; \
    esac; \
    node_path="v${NODE_VERSION}/node-v${NODE_VERSION}-linux-${node_arch}.tar.xz"; \
    curl -fsSL "${TUNA_NODE_MIRROR}/${node_path}" -o /tmp/node.tar.xz \
        || curl -fsSL "${NODE_FALLBACK_MIRROR}/${node_path}" -o /tmp/node.tar.xz; \
    tar -xJf /tmp/node.tar.xz -C /usr/local --strip-components=1; \
    rm -f /tmp/node.tar.xz; \
    node --version; \
    npm --version; \
    npm config set registry "${NPM_REGISTRY}"; \
    npm install -g "npm@${NPM_VERSION}"; \
    npm install -g \
        @types/node \
        axios \
        cheerio \
        csv-parse \
        csv-stringify \
        dayjs \
        eslint \
        fast-csv \
        handlebars \
        js-yaml \
        json2csv \
        lodash \
        markdown-it \
        npm-check-updates \
        papaparse \
        pnpm \
        postcss \
        postcss-cli \
        prettier \
        sass \
        ts-node \
        tsx \
        turndown \
        typescript \
        vite \
        xlsx \
        xml2js \
        yarn; \
    npm cache clean --force

#######################################
# Python virtual environment
# All packages live in /opt/venv (world-writable) so that non-root
# UIDs (e.g. the fastclaw process UID on the host) can run plain
# `pip install <pkg>` inside the sandbox without --user or sudo.
#######################################

RUN python -m venv /opt/venv

ENV VIRTUAL_ENV=/opt/venv
ENV PATH="/opt/venv/bin:$PATH"

#######################################
# Python analysis, document, and agent libraries
#######################################

RUN pip install --upgrade pip setuptools wheel \
    && pip install \
        aiofiles \
        aiohttp \
        akshare \
        altair \
        beautifulsoup4 \
        bokeh \
        bottleneck \
        chardet \
        charset-normalizer \
        click \
        cryptography \
        csvkit \
        duckdb \
        exchange-calendars \
        fastapi \
        fastparquet \
        flask \
        folium \
        ftfy \
        fugashi \
        html5lib \
        httpx \
        ipykernel \
        ipython \
        janome \
        jieba \
        jinja2 \
        joblib \
        jupyterlab \
        lxml \
        markdown \
        markdownify \
        matplotlib \
        mistune \
        networkx \
        nltk \
        numexpr \
        numpy \
        odfpy \
        openpyxl \
        orjson \
        pandas \
        pandas-datareader \
        pdfminer.six \
        pdfplumber \
        pillow \
        plotly \
        polars \
        premailer \
        pyarrow \
        pydantic \
        pydantic-settings \
        pymupdf \
        pypdf \
        pytesseract \
        python-dateutil \
        python-docx \
        python-magic \
        python-pptx \
        python-slugify \
        pytz \
        pyyaml \
        regex \
        requests \
        rich \
        scikit-learn \
        scipy \
        seaborn \
        sqlalchemy \
        statsmodels \
        sympy \
        tabulate \
        tenacity \
        tqdm \
        tushare \
        typer \
        tzdata \
        uv \
        uvicorn \
        weasyprint \
        xlrd \
        xlsxwriter \
        yfinance \
        yq \
    && find /usr/local /opt/venv -depth \( \
        \( -type d -a \( -name __pycache__ -o -name test -o -name tests \) \) \
        -o \( -type f -a \( -name '*.pyc' -o -name '*.pyo' \) \) \
        \) -exec rm -rf '{}' + \
    && rm -rf /root/.cache /tmp/* /var/tmp/* \
    && chmod -R a+w /opt/venv

#######################################
# Runtime validation
#######################################

RUN python --version \
    && pip --version \
    && python -c "import sys; assert sys.prefix == '/opt/venv', f'expected venv, got {sys.prefix}'" \
    && node --version \
    && npm --version \
    && gcc --version \
    && libreoffice --version \
    && pandoc --version \
    && tesseract --version

WORKDIR /workspace

CMD ["/bin/bash"]
