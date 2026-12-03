#!/usr/bin/env sh
set -eu

DEFAULT_BASE_URL="https://acu.best/v1"
DOMESTIC_BASE_URL="https://api.acucompute.com/v1"
FALLBACK_BASE_URL="https://acu-api-direct.jerrypsy.top/v1"
MIN_CODEX_VERSION="0.124.0"
PUBLIC_ASSET_BASE="https://api.acucompute.com"
DIRECT_ASSET_BASE="https://acu-api-direct.jerrypsy.top"
RAW_ASSET_BASE="https://raw.githubusercontent.com/jerry0012009/ClawRouter/main/tools/codex-acu"
PUBLIC_CODEX_MIRROR_BASE="$PUBLIC_ASSET_BASE/codex-releases"
DIRECT_CODEX_MIRROR_BASE="$DIRECT_ASSET_BASE/codex-releases"
OFFICIAL_CODEX_RELEASES_BASE="https://releases.openai.com/codex"

usage() {
  echo "usage: install.sh [--base-url URL] [--bin-dir DIR] [--acu-home DIR] [--skip-network-check] [--skip-live-verify]" >&2
}

base_url=
bin_dir=${CODEX_ACU_BIN_DIR:-${HOME}/.local/bin}
acu_home=${CODEX_ACU_HOME:-${XDG_DATA_HOME:-${HOME}/.local/share}/codex-acu}
native_bin_dir="$acu_home/bin"
skip_network_check=${CODEX_ACU_SKIP_NETWORK_CHECK:-0}
live_verify=${CODEX_ACU_LIVE_VERIFY:-1}
cli_verify=${CODEX_ACU_CLI_VERIFY:-0}
update_codex=${CODEX_ACU_UPDATE_CODEX:-1}
prefer_npm=${CODEX_ACU_PREFER_NPM:-auto}
release_cdn=${CODEX_ACU_RELEASE_CDN:-1}
while [ "$#" -gt 0 ]; do
  case "$1" in
    --base-url) base_url=${2:-}; shift 2 ;;
    --bin-dir) bin_dir=${2:-}; shift 2 ;;
    --acu-home) acu_home=${2:-}; shift 2 ;;
    --skip-network-check) skip_network_check=1; shift ;;
    --skip-live-verify) live_verify=0; shift ;;
    *) usage; exit 2 ;;
  esac
done

case "$base_url" in
  "") ;;
  https://*/v1) ;;
  *) echo "--base-url must be an HTTPS URL ending in /v1" >&2; exit 2 ;;
esac

download_file() {
  url=$1
  output=$2
  if command -v curl >/dev/null 2>&1; then
    curl -fsSL --connect-timeout 10 --max-time 30 "$url" -o "$output"
    return
  fi
  if command -v wget >/dev/null 2>&1; then
    wget -q -t 1 -T 30 -O "$output" "$url"
    return
  fi
  echo "curl or wget is required" >&2
  return 1
}

file_sha256() {
  path=$1
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$path" | awk '{print $1}'
    return
  fi
  if command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$path" | awk '{print $1}'
    return
  fi
  if command -v openssl >/dev/null 2>&1; then
    openssl dgst -sha256 "$path" | sed 's/^.*= //'
    return
  fi
  printf 'UNAVAILABLE\n'
}

codex_version() {
  "$1" --version 2>/dev/null | sed -n 's/.* \([0-9][0-9A-Za-z.+-]*\)$/\1/p' | head -n 1
}

version_at_least() {
  awk -v have="$1" -v need="$2" 'BEGIN {
    sub(/[-+].*$/, "", have)
    sub(/[-+].*$/, "", need)
    split(have, h, ".")
    split(need, n, ".")
    for (i = 1; i <= 3; i++) {
      hv = h[i] + 0
      nv = n[i] + 0
      if (hv > nv) exit 0
      if (hv < nv) exit 1
    }
    exit 0
  }'
}

usable_codex() {
  candidate=$1
  [ -x "$candidate" ] || return 1
  version=$(codex_version "$candidate")
  [ -n "$version" ] || return 1
  version_at_least "$version" "$MIN_CODEX_VERSION" || return 1
  "$candidate" --help >/dev/null 2>&1
}

patch_codex_installer() {
  # Keep OpenAI's platform selection, checksum verification and install logic.
  # The CDN serves only the archive; metadata and checksums stay on trusted sources.
  sed \
    -e 's|^RELEASES_BASE_URL="https://releases.openai.com/codex"$|RELEASES_BASE_URL="$CODEX_RELEASES_BASE_URL"|' \
    -e '/^  if \[ -z "\$fallback_url" \]; then$/i\
  [ "$CODEX_ACU_MIRROR_ONLY" = 0 ] || return 1
' \
    -e '/^      warn "releases.openai.com is unavailable; falling back to GitHub Releases."$/i\
      [ "$CODEX_ACU_MIRROR_ONLY" = 0 ] || return 1
' \
    -e '/^  if download_file "\$primary_url" "\$output" \&\&$/i\
  case "$fallback_url" in\
    https://github.com/openai/codex/releases/download/rust-v*/codex-package-*.tar.gz)\
      if [ "$CODEX_ACU_RELEASE_CDN" != 0 ] && [ -n "$expected_digest" ] &&\
        [ ! -e "$CODEX_ACU_CDN_ATTEMPT_FILE" ]; then\
        : > "$CODEX_ACU_CDN_ATTEMPT_FILE"\
        step "Trying GitHub release CDN (gh-proxy.com)"\
        if download_file "https://gh-proxy.com/$fallback_url" "$output" &&\
          verify_archive_digest "$output" "$expected_digest"; then\
          return 0\
        fi\
        warn "GitHub release CDN failed or failed SHA-256 verification; trying $primary_url."\
      fi\
      ;;\
  esac
' \
    -e 's/curl -fsSL .*"\$url" -o "\$output"$/curl -fSL --progress-bar --connect-timeout 10 --max-time 900 --speed-limit 16384 --speed-time 30 "$url" -o "$output"/' \
    -e 's/curl -fsSL .*"\$url"$/curl -fsSL --connect-timeout 10 --max-time 30 "$url"/' \
    -e 's/wget -q .* -O "\$output" "\$url"$/wget --progress=dot:giga -t 1 -T 30 -O "$output" "$url"/' \
    -e 's/wget -q .* -O - "\$url"$/wget -q -t 1 -T 30 -O - "$url"/' \
    -e 's/wget -q -O "\$output" "\$url"$/wget --progress=dot:giga -t 1 -T 30 -O "$output" "$url"/' \
    -e 's/wget -q -O - "\$url"$/wget -q -t 1 -T 30 -O - "$url"/' \
    "$1" > "$2" &&
    grep -Fxq 'RELEASES_BASE_URL="$CODEX_RELEASES_BASE_URL"' "$2" &&
    [ "$(grep -Fc '[ "$CODEX_ACU_MIRROR_ONLY" = 0 ] || return 1' "$2")" = 2 ] &&
    [ "$(grep -Fc 'if download_file "https://gh-proxy.com/$fallback_url" "$output" &&' "$2")" = 1 ] &&
    ! grep -Fq 'curl -fsSL "$url"' "$2" &&
    grep -Fq 'curl -fSL --progress-bar' "$2" &&
    sh -n "$2"
}

download_codex_installer() {
  installer_path=$1
  patched_path=$2
  for url in \
    "$DIRECT_CODEX_MIRROR_BASE/install.sh" \
    "$PUBLIC_CODEX_MIRROR_BASE/install.sh" \
    "https://chatgpt.com/codex/install.sh"; do
    if download_file "$url" "$installer_path"; then
      if patch_codex_installer "$installer_path" "$patched_path"; then
        return 0
      fi
      echo "Unsupported Codex installer format from $url; trying the next source." >&2
    fi
  done
  return 1
}

install_codex_official() {
  installer=$1
  patched_installer=$2
  echo "Installing the latest Codex CLI into the private ACU runtime..."
  if ! download_codex_installer "$installer" "$patched_installer"; then
    echo "Could not download a supported Codex standalone installer." >&2
    return 1
  fi
  for releases_base in \
    "$DIRECT_CODEX_MIRROR_BASE" \
    "$PUBLIC_CODEX_MIRROR_BASE" \
    "$OFFICIAL_CODEX_RELEASES_BASE"; do
    echo "Trying Codex releases from $releases_base..."
    mirror_only=1
    if [ "$releases_base" = "$OFFICIAL_CODEX_RELEASES_BASE" ]; then mirror_only=0; fi
    if (
      unset ACU_API_KEY
      export CODEX_NON_INTERACTIVE=1 \
        CODEX_INSTALL_DIR="$native_bin_dir" \
        CODEX_HOME="$acu_home/native-codex" \
        CODEX_RELEASE="${CODEX_ACU_CODEX_VERSION:-latest}" \
        CODEX_RELEASES_BASE_URL="$releases_base" \
        CODEX_ACU_MIRROR_ONLY="$mirror_only" \
        CODEX_ACU_RELEASE_CDN="$release_cdn" \
        CODEX_ACU_CDN_ATTEMPT_FILE="$tmp_dir/cdn-attempted" \
        CODEX_INSTALLER_USE_RELEASES_OPENAI_COM=1
      exec sh "$patched_installer"
    ); then
      if usable_codex "$native_bin_dir/codex"; then return 0; fi
      echo "Codex installer from $releases_base did not produce a usable binary." >&2
    else
      status=$?
      case "$status" in
        129|130|143) exit "$status" ;;
      esac
      echo "Codex installation from $releases_base failed (exit $status)." >&2
    fi
  done
  return 1
}

install_codex_npm() {
  command -v npm >/dev/null 2>&1 || return 1
  npm_prefix="$acu_home/npm"
  mkdir -p "$npm_prefix"
  codex_release=${CODEX_ACU_CODEX_VERSION:-latest}
  for registry in "https://registry.npmjs.org" "https://registry.npmmirror.com"; do
    echo "Installing Codex CLI $codex_release from $registry..."
    if npm install --global --prefix "$npm_prefix" "@openai/codex@$codex_release" \
      --include=optional --registry="$registry" --fetch-retries=1 --fetch-timeout=60000 &&
      usable_codex "$npm_prefix/bin/codex"; then
      return 0
    fi
  done
  return 1
}

find_managed_codex() {
  for candidate in \
    "$native_bin_dir/codex" \
    "$acu_home/npm/bin/codex" \
    "$acu_home/npm/codex"; do
    if [ -n "$candidate" ] && usable_codex "$candidate"; then
      printf '%s\n' "$candidate"
      return
    fi
  done
  return 1
}

find_system_codex() {
  candidate=$(command -v codex 2>/dev/null || true)
  if [ -n "$candidate" ] && usable_codex "$candidate"; then
    printf '%s\n' "$candidate"
    return
  fi
  return 1
}

endpoint_available() {
  endpoint=$1
  key=$2
  [ "$skip_network_check" = "1" ] && return 0
  command -v curl >/dev/null 2>&1 || return 1
  curl -fsS --connect-timeout 8 --max-time 20 \
    -H "Authorization: Bearer $key" \
    "$endpoint/models" >/dev/null
}

asset_is_current() {
  asset_kind=$1
  asset_path=$2
  case "$asset_kind" in
    launcher)
      grep -Fq "gpt-6-astra" "$asset_path" &&
        grep -Fq "gpt-6-luna" "$asset_path" &&
        grep -Fq "gpt-6-sol" "$asset_path" &&
        grep -Fq "gpt-6.1-sol" "$asset_path" &&
        grep -Fq "gpt-6.2-sol" "$asset_path" &&
        grep -Fq "gpt-6.2-astra" "$asset_path" &&
        grep -Fq "deepseek-v4.1-flash-1017" "$asset_path" &&
        grep -Fq "claude-opus-5-5" "$asset_path" &&
        grep -Fq "claude-fable-5-1" "$asset_path" &&
        grep -Fq "claude-fable-5-2" "$asset_path" &&
        grep -Fq "glm-5.3-flash" "$asset_path" &&
        grep -Fq "allowed_model" "$asset_path"
      ;;
    catalog)
      grep -Fq '"acu_catalog_revision": "image-capabilities-20261109"' "$asset_path" || return 1
      for model in \
        acu-auto \
        gpt-5.6-luna \
        gpt-5.6-terra \
        gpt-5.6-sol \
        gpt-6-astra \
        gpt-6-luna \
        gpt-6-sol \
        gpt-6.1-sol \
        gpt-6.2-sol gpt-6.2-astra \
        deepseek-v4.1-flash-1017 deepseek-v4.1-flash \
        claude-opus-5-5 claude-fable-5 claude-fable-5-1 claude-fable-5-2 \
        claude-sonnet-5 claude-opus-4-8 glm-5.3 glm-5.3-flash; do
        grep -Fq "\"slug\": \"$model\"" "$asset_path" || return 1
      done
      ;;
    *)
      return 1
      ;;
  esac
}

download_asset() {
  local_path=$1
  public_name=$2
  raw_name=$3
  output=$4
  asset_kind=$5
  if [ -n "$local_path" ] && [ -f "$local_path" ]; then
    cp "$local_path" "$output"
    if asset_is_current "$asset_kind" "$output"; then
      return
    fi
    echo "local $public_name is stale; trying remote sources" >&2
    rm -f "$output"
  fi
  for url in \
    "$PUBLIC_ASSET_BASE/$public_name" \
    "$DIRECT_ASSET_BASE/$public_name" \
    "$RAW_ASSET_BASE/$raw_name"; do
    if download_file "$url" "$output" && asset_is_current "$asset_kind" "$output"; then
      return
    fi
    rm -f "$output"
  done
  echo "failed to download current $public_name (GPT-6 Astra/Luna/Sol support required)" >&2
  return 1
}

register_path() {
  case ":${PATH}:" in
    *":${bin_dir}:"*) return ;;
  esac
  path_export="export PATH=\"${bin_dir}:\$PATH\""
  shell_name=$(basename "${SHELL:-sh}")
  profiles=
  case "$shell_name" in
    zsh) profiles="$HOME/.zprofile $HOME/.zshrc" ;;
    bash) profiles="$HOME/.bash_profile $HOME/.bashrc" ;;
    *) profiles="$HOME/.profile" ;;
  esac
  wrote_profile=0
  for profile in $profiles; do
    if [ -f "$profile" ]; then
      if ! grep -Fq "$bin_dir" "$profile"; then
        printf '\n%s\n' "$path_export" >> "$profile"
      fi
      wrote_profile=1
    fi
  done
  if [ "$wrote_profile" = "0" ]; then
    printf '%s\n' "$path_export" >> "$HOME/.profile"
  fi
}

mkdir -p "$bin_dir" "$native_bin_dir" "$acu_home"
chmod 700 "$acu_home"
tmp_dir=$(mktemp -d "${TMPDIR:-/tmp}/codex-acu-install.XXXXXX")
trap 'rm -rf "$tmp_dir"' EXIT
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 143' TERM

managed_codex=$(find_managed_codex || true)
native_codex=$managed_codex
runtime_refreshed=0
npm_attempted=0
if [ "$prefer_npm" = auto ]; then
  case "$managed_codex" in
    "$acu_home/npm/"*) prefer_npm=1 ;;
    *) prefer_npm=standalone ;;
  esac
fi
if [ "$update_codex" != "0" ] && [ "$prefer_npm" = 1 ]; then
  npm_attempted=1
  if install_codex_npm; then
    native_codex="$acu_home/npm/bin/codex"
    runtime_refreshed=1
  fi
fi
if [ -z "$native_codex" ]; then native_codex=$(find_system_codex || true); fi
if [ -z "$native_codex" ] || { [ "$update_codex" != "0" ] && [ "$runtime_refreshed" = "0" ]; }; then
  if install_codex_official "$tmp_dir/codex-install.sh" "$tmp_dir/codex-install-patched.sh"; then
    native_codex="$native_bin_dir/codex"
    runtime_refreshed=1
  fi
fi
if [ "$npm_attempted" = "0" ] && [ "$prefer_npm" != "0" ] &&
  { [ -z "$native_codex" ] || { [ "$update_codex" != "0" ] && [ "$runtime_refreshed" = "0" ]; }; }; then
  if install_codex_npm; then
    native_codex="$acu_home/npm/bin/codex"
    runtime_refreshed=1
  fi
fi
[ -z "$managed_codex" ] || [ "$update_codex" = "0" ] || [ "$runtime_refreshed" = "1" ] || {
  echo "Codex update failed; existing ACU runtime and configuration were retained. Close Codex and retry." >&2
  exit 1
}
[ -n "$native_codex" ] || { echo "Codex installation failed: no usable codex binary was found. See source errors above." >&2; exit 1; }

script_dir=
case "$0" in
  */*|install.sh)
    if [ -f "$0" ]; then
      script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" 2>/dev/null && pwd || true)
    fi
    ;;
esac
local_launcher=
local_catalog=
if [ -n "$script_dir" ]; then
  local_launcher="$script_dir/codex-acu"
  local_catalog="$script_dir/model-catalog.json"
fi
download_asset "$local_launcher" "codex-acu" "codex-acu" "$tmp_dir/codex-acu" launcher
download_asset "$local_catalog" "codex-acu-model-catalog.json" "model-catalog.json" "$tmp_dir/model-catalog.json" catalog
chmod 755 "$tmp_dir/codex-acu"
chmod 600 "$tmp_dir/model-catalog.json"
mv "$tmp_dir/codex-acu" "$bin_dir/codex-acu"
mv "$tmp_dir/model-catalog.json" "$acu_home/model-catalog.json"

credential_file="$acu_home/credentials"
existing_api_key=
if [ -s "$credential_file" ]; then
  existing_api_key=$(sed -n '1p' "$credential_file")
fi
api_key=${ACU_API_KEY:-$existing_api_key}
case "$api_key" in
  sk-?*) ;;
  *)
    echo "ACU_API_KEY must be provided in the install command and start with sk-" >&2
    echo "example: curl -fsSL $PUBLIC_ASSET_BASE/codex-acu-install.sh | ACU_API_KEY='sk-...' sh" >&2
    exit 2
    ;;
esac
case "$api_key" in
  *'
'*) echo "ACU_API_KEY must be a single line" >&2; exit 2 ;;
esac
if [ -n "$existing_api_key" ] && [ "$api_key" = "$existing_api_key" ]; then
  chmod 600 "$credential_file"
else
  credential_tmp="$acu_home/credentials.tmp"
  (umask 077; printf '%s\n' "$api_key" > "$credential_tmp")
  chmod 600 "$credential_tmp"
  mv "$credential_tmp" "$credential_file"
fi

if [ -z "$base_url" ]; then
  existing_base_url=$(sed -n 's/^base_url = "\(https:\/\/[^"]*\/v1\)"$/\1/p' "$acu_home/config.toml" 2>/dev/null | head -n 1)
  if [ -n "$existing_base_url" ]; then
    base_url=$existing_base_url
  fi
fi
if [ -z "$base_url" ]; then
  for candidate in "$DEFAULT_BASE_URL" "$DOMESTIC_BASE_URL" "$FALLBACK_BASE_URL"; do
    if endpoint_available "$candidate" "$api_key"; then
      base_url=$candidate
      break
    fi
  done
fi
[ -n "$base_url" ] || {
  echo "Neither ACU Responses endpoint is reachable with this API Key." >&2
  exit 1
}

config_tmp="$acu_home/config.toml.tmp"
cat >"$config_tmp" <<EOF
model = "acu-auto"
model_provider = "acu-founder-alpha"
model_reasoning_effort = "medium"
model_context_window = 1050000
model_auto_compact_token_limit = 900000
model_auto_compact_token_limit_scope = "total"
model_catalog_json = "$acu_home/model-catalog.json"

[model_providers.acu-founder-alpha]
name = "ACU Router Founder Alpha"
base_url = "$base_url"
env_key = "ACU_API_KEY"
wire_api = "responses"
EOF
chmod 600 "$config_tmp"
if [ -f "$acu_home/config.toml" ]; then
  migrated_config="$acu_home/config.toml.migrated"
  awk -v catalog_path="$acu_home/model-catalog.json" '
    function emit_missing(    line) {
      if (emitted) return
      if (!context) print "model_context_window = 1050000"
      if (!compact) print "model_auto_compact_token_limit = 900000"
      if (!scope) print "model_auto_compact_token_limit_scope = \"total\""
      if (!catalog) print "model_catalog_json = \"" catalog_path "\""
      emitted=1
    }
    BEGIN { context=0; compact=0; scope=0; catalog=0; emitted=0 }
    /^\[/ {
      emit_missing()
      print
      next
    }
    !emitted && /^model_context_window[[:space:]]*=/ {
      print "model_context_window = 1050000"
      context=1
      next
    }
    !emitted && /^model_auto_compact_token_limit[[:space:]]*=/ {
      print "model_auto_compact_token_limit = 900000"
      compact=1
      next
    }
    !emitted && /^model_auto_compact_token_limit_scope[[:space:]]*=/ {
      print "model_auto_compact_token_limit_scope = \"total\""
      scope=1
      next
    }
    !emitted && /^model_catalog_json[[:space:]]*=/ {
      print "model_catalog_json = \"" catalog_path "\""
      catalog=1
      next
    }
    { print }
    END { emit_missing() }
  ' "$acu_home/config.toml" > "$migrated_config"
  if cmp -s "$migrated_config" "$acu_home/config.toml"; then
    rm -f "$migrated_config"
  else
    chmod 600 "$migrated_config"
    mv "$migrated_config" "$acu_home/config.toml"
  fi
  rm -f "$config_tmp"
else
  mv "$config_tmp" "$acu_home/config.toml"
fi

printf '%s\n' "$native_codex" > "$acu_home/native-codex-path"
chmod 600 "$acu_home/native-codex-path"
native_config=${CODEX_NATIVE_HOME:-${HOME}/.codex}/config.toml
if [ -f "$native_config" ]; then
  file_sha256 "$native_config" > "$acu_home/native-config.sha256"
else
  printf '%s\n' MISSING > "$acu_home/native-config.sha256"
fi
chmod 600 "$acu_home/native-config.sha256"

CODEX_ACU_HOME="$acu_home" \
  CODEX_ACU_SKIP_ENDPOINT_PREFLIGHT="$skip_network_check" \
  "$bin_dir/codex-acu" doctor
if [ "$live_verify" != "0" ] && [ "$cli_verify" = "1" ]; then
  echo "Verifying a real Codex ACU request..."
  validation_output=$(CODEX_ACU_HOME="$acu_home" "$bin_dir/codex-acu" \
    exec --skip-git-repo-check --ephemeral "Return exactly CODEX_ACU_OK" 2>&1) || {
    printf '%s\n' "$validation_output" >&2
    echo "codex-acu live verification failed" >&2
    exit 1
  }
  printf '%s\n' "$validation_output" | grep -q 'CODEX_ACU_OK' || {
    printf '%s\n' "$validation_output" >&2
    echo "codex-acu verification did not return CODEX_ACU_OK" >&2
    exit 1
  }
fi

echo "codex-acu installed: $bin_dir/codex-acu"
echo "Codex version: $(codex_version "$native_codex")"
echo "ACU endpoint: $base_url"
register_path
case ":${PATH}:" in
  *":${bin_dir}:"*) ;;
  *) echo "Open a new terminal or run: export PATH=\"$bin_dir:\$PATH\"" ;;
esac
exit 0
