#!/bin/sh
# Writes answers.json from cases.txtar and generated.txtar (gen.go) with Swift Build's own
# xcconfig reader, in a pod of the official Swift image (the k3s repository's
# scripts/run-in-pod.sh; about 20 minutes on 2 CPUs):
#   scripts/run-in-pod.sh --image swift:6.4.4-noble --cpu 2 --memory 6Gi \
#     --timeout 3600 --copy internal/ext/xcconfig/testdata/oracle -- sh oracle.sh >answers.json
# It builds main.swift as a target of swift-build at the tag below, the release whose SWBMacro
# Xcode's build system is, and prints the answers on stdout.
set -eu
tag=swift-6.4.4-RELEASE
commit=d14e22d4e6e4032f7bf60cfe517d4536de127f11
here=$(pwd)
git clone -q --depth 1 --branch "$tag" https://github.com/swiftlang/swift-build.git /tmp/swb >&2
cd /tmp/swb
[ "$(git rev-parse HEAD)" = "$commit" ] || { echo "oracle: $tag is not $commit" >&2; exit 1; }
mkdir Sources/xcoracle
cp "$here/main.swift" Sources/xcoracle/main.swift
cat >>Package.swift <<'EOF'
package.targets.append(.executableTarget(name: "xcoracle", dependencies: ["SWBMacro", "SWBUtil"], path: "Sources/xcoracle", swiftSettings: swiftSettings(languageMode: .v5)))
package.products.append(.executable(name: "xcoracle", targets: ["xcoracle"]))
EOF
swift build -c release --product xcoracle >&2
.build/release/xcoracle /tmp/cases "$tag $commit, $(swift --version 2>/dev/null | head -n 1)" "$here/cases.txtar" "$here/generated.txtar"
