#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "$0")" && pwd)"
PKG_VERSION="${PKG_VERSION:-1.1.4-0001}"
APP_VERSION="${PKG_VERSION%%-*}"
FRP_VERSION="${FRP_VERSION:-0.72.0}"
DIST_DIR="${ROOT_DIR}/dist"
CACHE_DIR="${ROOT_DIR}/.cache"

mkdir -p "${DIST_DIR}" "${CACHE_DIR}"
rm -f "${DIST_DIR}"/*.spk

echo "==> Generating SPK icons..."
python3 "${ROOT_DIR}/spk/gen_icons.py" "${ROOT_DIR}/spk/icons"

download_frpc() {
    local goarch="$1"
    local tarball="frp_${FRP_VERSION}_linux_${goarch}.tar.gz"
    local url="https://github.com/fatedier/frp/releases/download/v${FRP_VERSION}/${tarball}"
    local cached="${CACHE_DIR}/${tarball}"
    local out_bin="${CACHE_DIR}/frpc_${goarch}"

    if [ ! -f "${out_bin}" ]; then
        if [ ! -f "${cached}" ]; then
            echo "==> Downloading ${url}..."
            curl -fSL "${url}" -o "${cached}"
        fi
        tar -xzf "${cached}" -C "${CACHE_DIR}" "frp_${FRP_VERSION}_linux_${goarch}/frpc"
        mv "${CACHE_DIR}/frp_${FRP_VERSION}_linux_${goarch}/frpc" "${out_bin}"
        rm -rf "${CACHE_DIR}/frp_${FRP_VERSION}_linux_${goarch}"
        chmod 755 "${out_bin}"
    fi
}

build_spk() {
    local syno_arch="$1"
    local goarch="$2"

    echo "==> Building SPK for Synology ${syno_arch} (linux/${goarch})..."
    download_frpc "${goarch}"

    local work_dir
    work_dir="$(mktemp -d)"
    trap 'rm -rf "${work_dir}"' RETURN

    local pkg_root="${work_dir}/package"
    local spk_root="${work_dir}/spk"
    mkdir -p "${pkg_root}/bin" "${pkg_root}/ui/images" "${pkg_root}/ui/web" "${spk_root}/conf" "${spk_root}/scripts"

    # Cross-compile static Go server binary
    (
        cd "${ROOT_DIR}"
        CGO_ENABLED=0 GOOS=linux GOARCH="${goarch}" \
            go build -trimpath -ldflags="-s -w -X main.appVersion=${APP_VERSION}" \
            -o "${pkg_root}/bin/frpcmgr-server" ./cmd/frpcmgr
    )

    # Bundle official frpc binary
    cp "${CACHE_DIR}/frpc_${goarch}" "${pkg_root}/bin/frpc"
    chmod 755 "${pkg_root}/bin/frpcmgr-server" "${pkg_root}/bin/frpc"

    # DSM UI registration, desktop window JS, CGI API entrypoint & isolated iframe assets (NEVER place style.css in ui/ root!)
    cp "${ROOT_DIR}/spk/ui/config" "${pkg_root}/ui/config"
    cp "${ROOT_DIR}/spk/ui/frpcmgr.js" "${pkg_root}/ui/frpcmgr.js"
    cp "${ROOT_DIR}/spk/ui/api.cgi" "${pkg_root}/ui/api.cgi"
    cp "${ROOT_DIR}/internal/web/static/index.html" "${pkg_root}/ui/web/index.html"
    cp "${ROOT_DIR}/internal/web/static/style.css" "${pkg_root}/ui/web/app.css"
    cp "${ROOT_DIR}/internal/web/static/app.js" "${pkg_root}/ui/web/app.js"
    chmod 755 "${pkg_root}/ui/api.cgi"
    cp "${ROOT_DIR}/spk/icons/icon_"*.png "${pkg_root}/ui/images/"

    local extract_size
    extract_size="$(du -sk "${pkg_root}" | awk '{print $1}')"

    # Create package.tgz
    tar -czf "${spk_root}/package.tgz" --owner=0 --group=0 -C "${pkg_root}" .

    # Copy SPK metadata, privilege, scripts, icons
    cp "${ROOT_DIR}/spk/conf/privilege" "${spk_root}/conf/privilege"
    cp "${ROOT_DIR}/spk/scripts/"* "${spk_root}/scripts/"
    chmod 755 "${spk_root}/scripts/"*
    cp "${ROOT_DIR}/spk/icons/PACKAGE_ICON.PNG" "${spk_root}/PACKAGE_ICON.PNG"
    cp "${ROOT_DIR}/spk/icons/PACKAGE_ICON_256.PNG" "${spk_root}/PACKAGE_ICON_256.PNG"

    sed \
        -e "s/@@VERSION@@/${PKG_VERSION}/g" \
        -e "s/@@ARCH@@/${syno_arch}/g" \
        -e "s/@@FRPC_VERSION@@/v${FRP_VERSION}/g" \
        -e "s/@@EXTRACTSIZE@@/${extract_size}/g" \
        "${ROOT_DIR}/spk/INFO.tmpl" > "${spk_root}/INFO"

    local spk_name="frpcmgr-${PKG_VERSION}-${syno_arch}.spk"
    local spk_path="${DIST_DIR}/${spk_name}"
    rm -f "${spk_path}"
    tar -cf "${spk_path}" --owner=0 --group=0 -C "${spk_root}" \
        INFO PACKAGE_ICON.PNG PACKAGE_ICON_256.PNG conf scripts package.tgz

    echo "    -> Built ${spk_path} ($(du -h "${spk_path}" | awk '{print $1}'))"
}

build_spk "x86_64" "amd64"
build_spk "armv8" "arm64"

echo "==> Done! Packages are in ${DIST_DIR}/"
ls -lh "${DIST_DIR}"/*.spk
