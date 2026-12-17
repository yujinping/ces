#!/bin/sh
# 安装 ces 最新 Release 到 /usr/local/bin（BIN_DIR 可覆盖）。
set -eu

REPO="yujinping/ces"
BIN_DIR="${BIN_DIR:-/usr/local/bin}"

os=$(uname -s | tr 'A-Z' 'a-z')
case "$os" in
darwin | linux) ;;
*)
	echo "不支持的系统: $os（Windows 请从 Releases 手动下载）" >&2
	exit 1
	;;
esac

arch=$(uname -m)
case "$arch" in
x86_64 | amd64) arch=amd64 ;;
arm64 | aarch64) arch=arm64 ;;
*)
	echo "不支持的架构: $arch" >&2
	exit 1
	;;
esac

tag=$(curl -fsSL "https://api.github.com/repos/$REPO/releases/latest" |
	sed -n 's/.*"tag_name": *"\([^"]*\)".*/\1/p' | head -n1)
[ -n "$tag" ] || {
	echo "无法获取最新 Release" >&2
	exit 1
}

asset="ces-$os-$arch"
base="https://github.com/$REPO/releases/download/$tag"
tmp=$(mktemp)
trap 'rm -f "$tmp"' EXIT

echo "下载 $base/$asset"
curl -fsSL "$base/$asset" -o "$tmp"

sums=$(curl -fsSL "$base/checksums.txt" 2>/dev/null || true)
if [ -n "$sums" ]; then
	want=$(printf '%s\n' "$sums" | awk -v a="$asset" '$2 == a { print $1 }')
	if [ -n "$want" ]; then
		if command -v sha256sum >/dev/null 2>&1; then
			got=$(sha256sum "$tmp" | awk '{ print $1 }')
		else
			got=$(shasum -a 256 "$tmp" | awk '{ print $1 }')
		fi
		[ "$got" = "$want" ] || {
			echo "校验和不匹配，已中止" >&2
			exit 1
		}
	fi
fi

mkdir -p "$BIN_DIR"
if [ ! -w "$BIN_DIR" ]; then
	echo "无法写入 $BIN_DIR；请用 sudo 运行，或设置 BIN_DIR=~/.local/bin" >&2
	exit 1
fi
chmod +x "$tmp"
mv "$tmp" "$BIN_DIR/ces"
echo "已安装 $tag 到 $BIN_DIR/ces"

case ":$PATH:" in
*":$BIN_DIR:"*) ;;
*) echo "提示：把 $BIN_DIR 加入 PATH 后即可直接运行 ces" ;;
esac
