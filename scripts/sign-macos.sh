#!/bin/sh
# Ad-hoc sign the macOS app bundle from any host (called by mygo via macos.signCommand).
# rcodesign without a certificate = ad-hoc signature, equivalent to codesign --sign - on macOS.
set -e
exec rcodesign sign "$1"
