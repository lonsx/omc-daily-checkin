#!/usr/bin/env bash
set -euo pipefail

ZIG_TARGET="$1"
GOARCH="$2"
STUBS="${RUNNER_TEMP}/darwin-stubs"
mkdir -p "${STUBS}/usr/lib" \
  "${STUBS}/System/Library/Frameworks/CoreFoundation.framework" \
  "${STUBS}/System/Library/Frameworks/Security.framework"

cat > "${STUBS}/usr/lib/libresolv.tbd" <<'EOF'
--- !tapi-tbd
tbd-version:     4
targets:         [ x86_64-macos, arm64-macos, arm64e-macos ]
install-name:    '/usr/lib/libresolv.9.dylib'
exports:
  - targets:         [ x86_64-macos, arm64-macos, arm64e-macos ]
    symbols:         [ _res_9_nclose, _res_9_ninit, _res_9_nsearch ]
...
EOF

cat > "${STUBS}/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation.tbd" <<'EOF'
--- !tapi-tbd
tbd-version:     4
targets:         [ x86_64-macos, arm64-macos, arm64e-macos ]
install-name:    '/System/Library/Frameworks/CoreFoundation.framework/Versions/A/CoreFoundation'
exports:
  - targets:         [ x86_64-macos, arm64-macos, arm64e-macos ]
    symbols:         [ _CFArrayAppendValue, _CFArrayCreateMutable, _CFArrayGetCount,
                       _CFArrayGetValueAtIndex, _CFDataCreate, _CFDataGetBytePtr,
                       _CFDataGetLength, _CFDateCreate, _CFDictionaryGetValueIfPresent,
                       _CFEqual, _CFErrorCopyDescription, _CFErrorGetCode,
                       _CFNumberGetValue, _CFRelease, _CFStringCreateExternalRepresentation,
                       _CFStringCreateWithBytes ]
...
EOF

cat > "${STUBS}/System/Library/Frameworks/Security.framework/Security.tbd" <<'EOF'
--- !tapi-tbd
tbd-version:     4
targets:         [ x86_64-macos, arm64-macos, arm64e-macos ]
install-name:    '/System/Library/Frameworks/Security.framework/Versions/A/Security'
exports:
  - targets:         [ x86_64-macos, arm64-macos, arm64e-macos ]
    symbols:         [ _SecCertificateCopyData, _SecCertificateCreateWithData,
                       _SecPolicyCreateSSL, _SecTrustCopyCertificateChain,
                       _SecTrustCreateWithCertificates, _SecTrustEvaluate,
                       _SecTrustEvaluateWithError, _SecTrustGetCertificateAtIndex,
                       _SecTrustGetCertificateCount, _SecTrustSetVerifyDate ]
...
EOF

WRAPPER="${RUNNER_TEMP}/zigcc-${GOARCH}-darwin.sh"
cat > "${WRAPPER}" <<EOF
#!/bin/sh
exec zig cc -target ${ZIG_TARGET} -L"${STUBS}/usr/lib" -F"${STUBS}/System/Library/Frameworks" -Wl,-headerpad_max_install_names "\$@"
EOF
chmod +x "${WRAPPER}"
echo "${WRAPPER}"
