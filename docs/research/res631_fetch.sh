#!/bin/sh
# Fetch the pinned upstream modules for the #631 research harness into
# $1 (default /tmp/res631-upstream). Modules are not checked in.
set -eu
S=${1:-/tmp/res631-upstream}
OC=53327083bc4248f6c1ce0b93865ce7a233179788 # github.com/openconfig/public
YM=96d24d44daa1dc61760b5f352487c1bd5d90a6f1 # github.com/YangModels/yang
oc() { curl -sfL "https://raw.githubusercontent.com/openconfig/public/$OC/release/models/$1" -o "$2/$(basename "$1")"; }
ym() { curl -sfL "https://raw.githubusercontent.com/YangModels/yang/$YM/$1" -o "$2/$(basename "$1")"; }
mkdir -p "$S/oc-if" "$S/ietf-ip" "$S/oc-all"

for p in interfaces/openconfig-interfaces.yang interfaces/openconfig-if-ethernet.yang \
         openconfig-extensions.yang types/openconfig-types.yang types/openconfig-yang-types.yang \
         optical-transport/openconfig-transport-types.yang platform/openconfig-platform-types.yang; do
  oc "$p" "$S/oc-if"
done
for p in standard/ietf/RFC/ietf-interfaces@2018-02-20.yang standard/ietf/RFC/ietf-yang-types@2025-12-22.yang \
         standard/iana/iana-if-type@2026-10-23.yang; do
  ym "$p" "$S/oc-if"
done
for p in standard/ietf/RFC/ietf-interfaces@2018-02-20.yang standard/ietf/RFC/ietf-ip@2018-02-22.yang \
         standard/ietf/RFC/ietf-inet-types@2025-12-22.yang standard/ietf/RFC/ietf-yang-types@2025-12-22.yang \
         standard/iana/iana-if-type@2026-10-23.yang; do
  ym "$p" "$S/ietf-ip"
done

# oc-all: the whole release/models tree plus the IETF modules it imports.
T=$(mktemp -d)
curl -sfL "https://codeload.github.com/openconfig/public/tar.gz/$OC" -o "$T/oc.tgz"
tar -xzf "$T/oc.tgz" -C "$T"
find "$T" -path '*release/models*' -name '*.yang' -exec cp {} "$S/oc-all/" \;
rm -rf "$T"
cp "$S/ietf-ip/iana-if-type@"*.yang "$S/ietf-ip/ietf-inet-types@"*.yang \
   "$S/ietf-ip/ietf-interfaces@"*.yang "$S/ietf-ip/ietf-yang-types@"*.yang "$S/oc-all/"
ym standard/ietf/RFC/ietf-yang-metadata@2016-08-05.yang "$S/oc-all"

# oc-if-noposix: oc-if with the oc-ext:posix-pattern statements removed
# (the G2 workaround).
rm -rf "$S/oc-if-noposix"; cp -R "$S/oc-if" "$S/oc-if-noposix"
sed -i.bak -E "/^[[:space:]]*oc-ext:posix-pattern .*;[[:space:]]*$/d" "$S/oc-if-noposix/"*.yang
perl -0pi -e "s/\n\s*oc-ext:posix-pattern\s*\n(\s*\+?\s*'[^']*'\s*\n?)+;?//g" "$S/oc-if-noposix/openconfig-yang-types.yang"
rm -f "$S/oc-if-noposix/"*.bak
echo "fetched into $S"
