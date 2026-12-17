#!/usr/bin/env bash
# ces 端到端测试：add / update / sync（本地与远端），以及软链替换。
set -u

BIN="${BIN:-$(cd "$(dirname "$0")" && pwd)/bin/ces}"
WORK="${WORK:-$(mktemp -d /tmp/ces-e2e.XXXXXX)}"
# 固定宿主 module cache：下面会把 HOME 改到临时目录，否则 Go 会去新 HOME 重新下载依赖。
: "${GOMODCACHE:=$(go env GOMODCACHE)}"
export GOMODCACHE
export CES_CACHE="$WORK/cache"
export HOME="$WORK/home"
UP="$WORK/up"
REPO="$WORK/repo"
FAILED=0
GOLDEN="${GOLDEN:-$(cd "$(dirname "$0")" && pwd)/testdata/sync-dryrun.out}"

say() { printf '\n== %s\n' "$*"; }
fail() { printf 'FAIL: %s\n' "$*"; FAILED=1; }
ok() { printf 'ok: %s\n' "$*"; }

hash_dir() {
	(cd "$1" && find . -type f | LC_ALL=C sort | while read -r f; do
		printf '%s\n' "$f"
		hash_file "$f"
	done) | (if command -v sha256sum >/dev/null 2>&1; then sha256sum; else shasum -a 256; fi) | awk '{ print $1 }'
}

hash_file() {
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum "$1" | awk '{ print $1 }'
	else
		shasum -a 256 "$1" | awk '{ print $1 }'
	fi
}

expect() {
	local want="$1"
	shift
	"$@" >"$WORK/out.txt" 2>&1
	local got=$?
	if [ "$got" -ne "$want" ]; then
		fail "期望退出码 ${want}，实际 ${got}：$*"
		sed 's/^/    /' "$WORK/out.txt"
	else
		ok "退出码 ${got}：$*"
	fi
}

skill() {
	mkdir -p "$1/skills/$2"
	printf -- '---\nname: %s\ndescription: %s\n---\n%s\n' "$2" "${3:-$2 skill}" "${4:-v1}" >"$1/skills/$2/SKILL.md"
}

gitinit() {
	(cd "$1" && git init -q -b main && git config user.email e2e@test.local && git config user.name e2e)
}

gitsave() {
	(cd "$1" && git add -A && git -c user.email=e2e@test.local -c user.name=e2e commit -qm "${2:-init}")
}

say "构建"
(cd "$(dirname "$0")" && GOCACHE="$WORK/gocache" GOTMPDIR="$WORK" go build -o "$BIN" .) || {
	echo "构建失败"
	exit 1
}

mkdir -p "$HOME/.config/ces" "$WORK"

say "1. 集合站 add：只写 lock，不安装、不存仓库副本"
skill "$UP/remote" remote "remote skill" r1
gitinit "$UP/remote"
gitsave "$UP/remote" r1
mkdir -p "$REPO/skills" "$REPO/config/skills"
gitinit "$REPO"
cat >"$WORK/index.json" <<EOF
{"version":1,"skills":[{"name":"remote","repo":"file://$UP/remote","ref":"main","path":"skills/remote"}]}
EOF
cat >"$REPO/config/skills/config.toml" <<EOF
[registry]
index = "file://$WORK/index.json"
EOF
expect 0 "$BIN" add remote --root "$REPO"
grep -q '"source": "registry"' "$REPO/skills.lock.d/remote.json" || fail "lock 未标记 registry"
[ -e "$REPO/skills/remote" ] && fail "add 不应在仓库里存副本"
[ -e "$WORK/install1/remote" ] && fail "add 不应安装"

say "2. sync 把 registry 装成真实目录"
expect 0 "$BIN" sync --root "$REPO" --dir "$WORK/install1"
[ -f "$WORK/install1/remote/SKILL.md" ] || fail "sync 未安装 remote"
[ -L "$WORK/install1/remote" ] && fail "安装结果应是真实目录"
grep -q r1 "$WORK/install1/remote/SKILL.md" || fail "安装内容不对"

say "3. update 自动登记 builtin，sync 安装"
skill "$REPO" local "local skill"
expect 0 "$BIN" update --root "$REPO"
grep -q '"source": "builtin"' "$REPO/skills.lock.d/local.json" || fail "update 未登记 builtin"
expect 0 "$BIN" sync --root "$REPO" --dir "$WORK/install1"
[ -f "$WORK/install1/local/SKILL.md" ] || fail "sync 未安装 builtin"

say "4. update --check 有变化退出 1，--dry-run 不写文件"
skill "$REPO" another "another skill"
BEFORE=$(hash_dir "$REPO/skills.lock.d")
expect 1 "$BIN" update --root "$REPO" --check
[ "$BEFORE" = "$(hash_dir "$REPO/skills.lock.d")" ] || fail "--check 修改了 lock"
expect 0 "$BIN" update --root "$REPO" --dry-run
[ "$BEFORE" = "$(hash_dir "$REPO/skills.lock.d")" ] || fail "--dry-run 修改了 lock"
expect 0 "$BIN" update --root "$REPO"
[ -f "$REPO/skills.lock.d/another.json" ] || fail "update 未登记 another"

say "5. vendor add + migrate：删除仓库副本，转 registry"
skill "$UP/vendor" vendor "vendor skill" v1
gitinit "$UP/vendor"
gitsave "$UP/vendor" v1
expect 0 "$BIN" add vendor --repo "file://$UP/vendor" --vendor --root "$REPO"
[ -d "$REPO/skills/vendor" ] || fail "vendor add 未写仓库副本"
expect 2 sh -c "'$BIN' update --root '$REPO' --migrate </dev/null"
[ -d "$REPO/skills/vendor" ] || fail "未确认时不应迁移"
expect 0 "$BIN" update --root "$REPO" --migrate --yes
[ -e "$REPO/skills/vendor" ] && fail "migrate 后仓库副本应删除"
[ -f "$REPO/skills.lock.d/vendor.json" ] || fail "migrate 删掉了 lock 条目"
grep -q '"source": "registry"' "$REPO/skills.lock.d/vendor.json" || fail "migrate 未标 registry"
expect 0 "$BIN" sync --root "$REPO" --dir "$WORK/install1"
[ -f "$WORK/install1/vendor/SKILL.md" ] || fail "migrate 后 sync 未安装 vendor"

say "6. 安装目录是整目录软链：删除软链，写真实目录"
ln -s "$REPO/skills" "$WORK/install-link"
expect 0 "$BIN" sync --root "$REPO" --dir "$WORK/install-link"
[ -L "$WORK/install-link" ] && fail "整目录软链应被删除"
[ -d "$WORK/install-link/local" ] || fail "软链替换后缺少 local"
[ -L "$WORK/install-link/local" ] && fail "managed 技能应是真实目录"

say "7. 单技能是软链：删除软链，写真实目录"
mkdir -p "$WORK/install-single"
ln -s "$REPO/skills/local" "$WORK/install-single/local"
expect 0 "$BIN" sync --root "$REPO" --dir "$WORK/install-single"
[ -L "$WORK/install-single/local" ] && fail "单技能软链应被删除"
[ -f "$WORK/install-single/local/SKILL.md" ] || fail "单技能未写入真实目录"

say "8. registry 跟上游更新，sync 部署新内容"
(cd "$UP/remote" && printf -- '---\nname: remote\ndescription: remote v2\n---\nr2\n' >skills/remote/SKILL.md && git add -A && git -c user.email=e2e@test.local -c user.name=e2e commit -qm r2)
expect 0 "$BIN" update --root "$REPO"
expect 0 "$BIN" sync --root "$REPO" --dir "$WORK/install1"
grep -q r2 "$WORK/install1/remote/SKILL.md" || fail "registry 未更新到 r2"
[ -d "$REPO/skills/remote" ] && fail "registry 不应写仓库副本"

say "9. sync --dry-run 不创建目录，输出与 golden 逐字节一致"
expect 0 "$BIN" sync --root "$REPO" --dir "$WORK/install-dry" --dry-run
[ -e "$WORK/install-dry" ] && fail "dry-run 创建了安装目录"
grep -q "将安装" "$WORK/out.txt" || fail "dry-run 未输出计划"
sed -e "s|$WORK|@WORK@|g" -e "s|$HOME|@HOME@|g" "$WORK/out.txt" >"$WORK/out.norm"
if [ ! -f "$GOLDEN" ]; then
	mkdir -p "$(dirname "$GOLDEN")"
	cp "$WORK/out.norm" "$GOLDEN"
	ok "已生成 golden：$GOLDEN"
elif ! diff -u "$GOLDEN" "$WORK/out.norm" >"$WORK/golden.diff"; then
	fail "sync --dry-run 输出与 golden 不一致"
	sed 's/^/    /' "$WORK/golden.diff"
else
	ok "sync --dry-run 输出与 golden 一致"
fi

say "10. 消费端：从远端仓库 sync，无本地 clone"
gitsave "$REPO" "author snapshot"
cat >"$HOME/.config/ces/config.toml" <<EOF
[repository]
repo = "file://$REPO"
ref = "main"

[install]
dir = "$WORK/install2"
EOF
expect 0 "$BIN" sync
[ -f "$WORK/install2/remote/SKILL.md" ] || fail "消费端未安装 registry"
[ -f "$WORK/install2/local/SKILL.md" ] || fail "消费端未安装 builtin"
[ -f "$WORK/install2/another/SKILL.md" ] || fail "消费端未安装 another"
[ -e "$WORK/repo-clone" ] && fail "不应创建额外 clone"

say "10b. 旧 [remote] 配置仍兼容"
cat >"$WORK/legacy-remote.toml" <<EOF
[remote]
repo = "file://$REPO"
ref = "main"

[install]
dir = "$WORK/install-legacy-remote"
EOF
expect 0 "$BIN" sync --config "$WORK/legacy-remote.toml"
[ -f "$WORK/install-legacy-remote/remote/SKILL.md" ] || fail "旧 [remote] 配置未生效"

say "11. 消费端 --from 覆盖配置"
expect 0 "$BIN" sync --from "file://$REPO" --ref main --dir "$WORK/install3"
[ -f "$WORK/install3/local/SKILL.md" ] || fail "--from 覆盖未生效"

say "12. 输出 JSON"
expect 0 "$BIN" sync --root "$REPO" --dir "$WORK/install1" --json
python3 - "$WORK/out.txt" <<'EOF' || fail "sync --json 不是合法 JSON"
import json,sys
d=json.load(open(sys.argv[1]))
assert d["mode"]=="local"
assert len(d["skills"])>0
EOF

say "13. sync 默认清理 lock 中已删除的技能"
expect 0 "$BIN" sync --root "$REPO" --dir "$WORK/install-prune"
[ -f "$WORK/install-prune/another/SKILL.md" ] || fail "初始未安装 another"
[ -f "$WORK/install-prune/.skills-manifest.json" ] || fail "未写入安装记录"
rm -rf "$REPO/skills/another"
expect 0 "$BIN" update --root "$REPO"
[ -e "$REPO/skills.lock.d/another.json" ] && fail "another 未从 lock 移除"
expect 0 "$BIN" sync --root "$REPO" --dir "$WORK/install-prune"
[ -e "$WORK/install-prune/another" ] && fail "默认未清理 another"
[ -f "$WORK/install-prune/remote/SKILL.md" ] || fail "清理误删 lock 内技能"
mkdir -p "$WORK/install-prune/handmade"
echo keep >"$WORK/install-prune/handmade/x"
expect 0 "$BIN" sync --root "$REPO" --dir "$WORK/install-prune"
[ -f "$WORK/install-prune/handmade/x" ] || fail "清理删除了非 manifest 目录"

say "14. --no-prune 保留 lock 外已装技能"
expect 0 "$BIN" sync --root "$REPO" --dir "$WORK/install-noprune"
[ -d "$WORK/install-noprune/local" ] || fail "初始未安装 local"
rm -rf "$REPO/skills/local"
expect 0 "$BIN" update --root "$REPO"
[ -e "$REPO/skills.lock.d/local.json" ] && fail "local 未从 lock 移除"
expect 0 "$BIN" sync --root "$REPO" --dir "$WORK/install-noprune" --no-prune
[ -d "$WORK/install-noprune/local" ] || fail "--no-prune 仍然删除了 local"

say "15. 没有安装记录的旧目录不做清理"
mkdir -p "$WORK/install-legacy/stranger"
expect 0 "$BIN" sync --root "$REPO" --dir "$WORK/install-legacy"
[ -d "$WORK/install-legacy/stranger" ] || fail "无记录时误删陌生目录"
[ -f "$WORK/install-legacy/remote/SKILL.md" ] || fail "legacy 目录未安装"

say "16. 删掉最后一个自建技能后 lock 清空"
mkdir -p "$WORK/last/skills/solo"
git init -q -b main "$WORK/last"
cat >"$WORK/last/skills/solo/SKILL.md" <<'SKILL'
---
name: solo
description: solo
---
v
SKILL
expect 0 "$BIN" update --root "$WORK/last"
[ -f "$WORK/last/skills.lock.d/solo.json" ] || fail "solo 未登记"
rm -rf "$WORK/last/skills/solo"
expect 0 "$BIN" update --root "$WORK/last"
[ -e "$WORK/last/skills.lock.d/solo.json" ] && fail "最后一个条目未从 lock 移除"
[ -d "$WORK/last/skills.lock.d" ] || fail "lock 目录不应删除"

say "17. 空目录与无效 SKILL.md 不登记"
mkdir -p "$WORK/empty/skills/good" "$WORK/empty/skills/hollow"
git init -q -b main "$WORK/empty"
cat >"$WORK/empty/skills/good/SKILL.md" <<'SKILL'
---
name: good
description: good
---
v
SKILL
: >"$WORK/empty/skills/hollow/SKILL.md"
expect 0 "$BIN" update --root "$WORK/empty"
[ -f "$WORK/empty/skills.lock.d/good.json" ] || fail "有效技能未登记"
[ -e "$WORK/empty/skills.lock.d/hollow.json" ] && fail "空的 SKILL.md 被登记"
rm -f "$WORK/empty/skills/good/SKILL.md"
expect 0 "$BIN" update --root "$WORK/empty"
[ -e "$WORK/empty/skills.lock.d/good.json" ] && fail "删掉 SKILL.md 后条目未移除"

say "18. ces init + sync：新机器三步接入"
expect 0 "$BIN" init --repo "file://$REPO" --ref main --dir "$WORK/install-init" --machine e2e-mini --config "$WORK/init-config.toml"
[ -f "$WORK/init-config.toml" ] || fail "init 未写配置"
grep -q 'repo = "file://' "$WORK/init-config.toml" || fail "init 配置缺 repo"
grep -q 'name = "e2e-mini"' "$WORK/init-config.toml" || fail "init 配置缺机器名"
expect 0 "$BIN" sync --config "$WORK/init-config.toml"
[ -f "$WORK/install-init/remote/SKILL.md" ] || fail "init 后 sync 未安装技能"

say "19. [workspace].root 只用于本地编辑和显式 --root"
expect 0 "$BIN" init --root "$REPO" --config "$WORK/root-config.toml"
grep -q '^\[workspace\]' "$WORK/root-config.toml" || fail "init 未写 [workspace]"
grep -q "root = \"$REPO\"" "$WORK/root-config.toml" || fail "init 未写 workspace.root"
expect 2 "$BIN" sync --config "$WORK/root-config.toml" --dir "$WORK/install-root"
expect 0 "$BIN" sync --config "$WORK/root-config.toml" --root "$REPO" --dir "$WORK/install-root"
[ -f "$WORK/install-root/remote/SKILL.md" ] || fail "显式 --root 未使用 workspace"

say "20. [workspace].root 不影响默认 sync"
mkdir -p "$WORK/other"
gitinit "$WORK/other"
skill "$WORK/other" onlyws "workspace only"
gitsave "$WORK/other" "workspace skill"
expect 0 "$BIN" update --root "$WORK/other"
cat >"$WORK/isolate-config.toml" <<EOF
[repository]
repo = "file://$REPO"
ref = "main"

[workspace]
root = "$WORK/other"

[install]
dir = "$WORK/install-isolate"
EOF
expect 0 "$BIN" sync --config "$WORK/isolate-config.toml"
[ -f "$WORK/install-isolate/remote/SKILL.md" ] || fail "默认 sync 未使用 repository"
[ -e "$WORK/install-isolate/onlyws" ] && fail "默认 sync 误用了 workspace"
expect 0 "$BIN" sync --config "$WORK/isolate-config.toml" --root "$WORK/other" --dir "$WORK/install-ws"
[ -f "$WORK/install-ws/onlyws/SKILL.md" ] || fail "显式 sync --root 未使用 workspace"

if [ "$FAILED" -ne 0 ]; then
	echo
	echo "有失败项"
	exit 1
fi
echo
echo "全部通过（工作目录 ${WORK}）"
