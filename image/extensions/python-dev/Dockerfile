# check=skip=InvalidDefaultArgInFrom
# emu image extension template: a Python repo's gate toolset (#179).
# Adds poetry, ruff, ty, basedpyright, pyright and pytest; shellcheck comes from the base image. The base image's
# Python (3.13) and uv are used; the repo's own dependencies still come from `poetry install` or `uv sync` in the
# session (PyPI is allowed). The Python tools go into /opt/python-dev from requirements.txt, whose wheels are all
# checked by sha256. Build: emu build --image <name>.
ARG BASE
FROM ${BASE}
USER root

ARG POETRY_VERSION
ARG BASEDPYRIGHT_VERSION
ARG RUFF_VERSION
ARG TY_VERSION
ARG PYTEST_VERSION
ARG PYRIGHT_VERSION
COPY requirements.txt /tmp/requirements.txt
# HOME is /root: nothing here may write into /home/agent, which would seed root-owned files into every session HOME.
RUN set -eu; export HOME=/root UV_CACHE_DIR=/tmp/uv-cache; \
    for p in "poetry==$POETRY_VERSION" "basedpyright==$BASEDPYRIGHT_VERSION" "ruff==$RUFF_VERSION" "ty==$TY_VERSION" "pytest==$PYTEST_VERSION"; do \
      grep -q "^$p " /tmp/requirements.txt || { echo "requirements.txt does not pin $p" >&2; exit 1; }; \
    done; \
    uv venv --python python3 /opt/python-dev; \
    uv pip install --python /opt/python-dev/bin/python --require-hashes --no-deps -r /tmp/requirements.txt; \
    for t in poetry ruff ty basedpyright pytest; do ln -s "/opt/python-dev/bin/$t" "/usr/local/bin/$t"; done; \
    NPM_CONFIG_PREFIX=/usr/local npm install -g --ignore-scripts --no-audit --no-fund "pyright@$PYRIGHT_VERSION"; \
    rm -rf /tmp/requirements.txt /tmp/uv-cache /root/.npm; \
    chmod -R a+rX /opt/python-dev; \
    poetry --version; pytest --version; ruff --version; ty --version; basedpyright --version; pyright --version

USER agent
