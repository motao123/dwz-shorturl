#!/usr/bin/env bash
# ============================================================
# DWZ 短网址系统 — 发布流程自动化（P3-6）
#
# 把一个 tag 的发布前后要做的人工核对，收成一条可本地跑、也可 CI 跑的脚本：
#   1) 版本一致性：frontend/package.json == openapi.json 的 info.version
#      == CHANGELOG 版本段落，且 tag（vX.Y.Z）与版本号一致
#   2) 三远端一致性：cnb / github / gitee 上的 master、annotated tag 对象
#      与 ^{} 解引用 commit 三者必须逐一对齐（轻量 tag 直接判失败）
#   3) CI 状态汇总：GitHub Actions 运行状态（gh）+ CNB 构建状态（cnb CLI），
#      任一工具/远端不可用时**明确标注跳过原因**，不静默当成功
#   4) GitHub Release：用 CHANGELOG 对应段落作发布说明，已存在则 edit
#      （不重复创建），不存在则 create
#
# 用法：
#   bash deploy/release.sh --dry-run                 # 只打印计划与校验结果，不写外部状态
#   bash deploy/release.sh --tag=v1.1.7 --dry-run     # 指定 tag（默认 v<package.json version>）
#   bash deploy/release.sh --tag=v1.1.7               # 正式执行（会创建/更新 GitHub Release）
#   bash deploy/release.sh --print-notes=v1.1.7       # 只把该版本的 CHANGELOG 段落打到 stdout
#
# 可选开关：
#   --skip-ci          跳过 CI 状态汇总（离线演练用）
#   --skip-release     只做校验，不碰 GitHub Release（本地缺 gh 时也可用）
#   --local-only       只做本地校验：版本号 / CHANGELOG 段落 / 本地 annotated tag
#                      （不看远端、不查 CI、不碰 Release；CNB tag 流水线与本地预检用）
#   --strict           远端缺失 / 跳过项也算失败（CI 上建议打开）
#   -h, --help         显示本帮助
#
# 远端解析规则（找不到远端名时按 URL 域名自动识别，均可用环境变量覆盖）：
#   DWZ_REMOTE_CNB / DWZ_REMOTE_GITHUB / DWZ_REMOTE_GITEE
#   值可以是 `git remote` 里的远端名，也可以直接是仓库 URL
#   （例：DWZ_REMOTE_GITEE=https://gitee.com/<org>/<repo>.git）
#
# 本脚本不硬编码任何令牌：GitHub 侧走 gh 自身的凭据（GH_TOKEN / gh auth login），
# CNB 侧走 cnb CLI 自身的凭据，git 侧走 git 自身的凭据/SSH agent。
#
# 退出码：0 全部通过；1 任一校验失败；2 参数错误
# ============================================================
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"

DRY_RUN=0
SKIP_CI=0
SKIP_RELEASE=0
LOCAL_ONLY=0
STRICT=0
TAG=""
PRINT_NOTES=""

for arg in "$@"; do
  case "$arg" in
    --tag=*)         TAG="${arg#*=}" ;;
    --print-notes=*) PRINT_NOTES="${arg#*=}" ;;
    --dry-run)       DRY_RUN=1 ;;
    --skip-ci)       SKIP_CI=1 ;;
    --skip-release)  SKIP_RELEASE=1 ;;
    --local-only)    LOCAL_ONLY=1 ;;
    --strict)        STRICT=1 ;;
    -h|--help)
      # 打印文件头注释块（跳过 shebang 与首尾两道分隔线）
      awk '
        /^# =+/ { n++; if (n == 1) next; exit }
        n >= 1 { sub(/^# ?/, ""); print }
      ' "$0"
      exit 0 ;;
    *) echo "[ERR] 未知参数：$arg（bash deploy/release.sh --help 查看用法）" >&2; exit 2 ;;
  esac
done

if [ "$DRY_RUN" = 1 ]; then MODE_LABEL="dry-run（不产生任何外部写入）"; else MODE_LABEL="正式执行"; fi

log()  { printf '\033[1;34m==>\033[0m %s\n' "$*"; }
note() { printf '    %s\n' "$*"; }
warn() { printf '\033[1;33m[!]\033[0m %s\n' "$*" >&2; }

ERRORS=()
FAIL=0
err() { printf '\033[1;31m[ERR]\033[0m %s\n' "$*" >&2; ERRORS+=("$*"); FAIL=1; }

# 跳过项要看得见：strict 模式下"跳过"= 失败，否则只告警。
skip() {
  if [ "$STRICT" = 1 ]; then
    err "strict 模式下的跳过项视为失败：$*"
  else
    warn "跳过：$*"
  fi
}

# --- 版本号读取 -----------------------------------------------------------
pkg_version() {
  [ -f "$ROOT/frontend/package.json" ] || return 1
  # 用 awk 直接读文件（不走 | head 早退管道）：set -o pipefail 下生产者可能
  # 收到 SIGPIPE 把正常脚本打成 exit 141。
  awk '
    /^[[:space:]]*"version"[[:space:]]*:[[:space:]]*"/ {
      line = $0
      sub(/^[[:space:]]*"version"[[:space:]]*:[[:space:]]*"/, "", line)
      sub(/".*/, "", line)
      print line
      exit
    }' "$ROOT/frontend/package.json"
}

openapi_version() {
  [ -f "$ROOT/openapi.json" ] || return 1
  awk '
    /^  "info": \{/ { info = 1 }
    info && /"version"/ {
      line = $0
      sub(/.*"version"[ \t]*:[ \t]*"/, "", line)
      sub(/".*/, "", line)
      print line
      exit
    }' "$ROOT/openapi.json"
}

# 取 CHANGELOG 里 `## vX.Y.Z ...` 这一段的正文（到下一个 `## ` 标题为止，去尾部空行）
changelog_notes() {
  awk -v t="$1" '
    /^## / {
      if (found) { exit }
      if (split($0, a, " ") >= 2 && a[2] == t) { found = 1; buf[++n] = $0; last = n; next }
    }
    found {
      buf[++n] = $0
      if ($0 !~ /^[[:space:]]*$/) { last = n }
    }
    END { if (!found) exit 1; for (i = 1; i <= last; i++) print buf[i] }
  ' "$ROOT/CHANGELOG.md"
}

# --- --print-notes：给 CI 工作流取发布说明的单一入口 -----------------------
if [ -n "$PRINT_NOTES" ]; then
  want_pkg="$(pkg_version || true)"
  notes="$(changelog_notes "$PRINT_NOTES" || true)"
  if [ -z "$notes" ]; then
    echo "[ERR] CHANGELOG.md 中找不到 $PRINT_NOTES 的版本段落（标题形如：## $PRINT_NOTES — YYYY-MM-DD）" >&2
    exit 1
  fi
  if [ -n "$want_pkg" ] && [ "v$want_pkg" != "$PRINT_NOTES" ]; then
    echo "[ERR] tag $PRINT_NOTES 与 frontend/package.json 的版本 v$want_pkg 不一致" >&2
    exit 1
  fi
  printf '%s\n' "$notes"
  exit 0
fi

# --- 远端解析 -------------------------------------------------------------
detect_remote() { # $1 = URL 关键字（如 github.com）
  # awk 不提前 exit：必须把 git 的输出全部读掉，否则 git 可能因管道关闭收到
  # SIGPIPE，在 pipefail 下让整条命令失败。
  git -C "$ROOT" remote -v 2>/dev/null \
    | awk -v kw="$1" '$3 == "(fetch)" && index($2, kw) > 0 && !found { print $1; found = 1 }'
}

remote_url() { # $1 = 远端名或 URL
  if git -C "$ROOT" remote 2>/dev/null | grep -qxF "$1"; then
    git -C "$ROOT" remote get-url "$1" 2>/dev/null || true
  else
    printf '%s' "$1"
  fi
}

slug_from_url() { # https://host/owner/repo.git | git@host:owner/repo.git -> owner/repo
  printf '%s' "$1" | sed -E 's#^[a-zA-Z+]+://[^/]+/##; s#^git@[^:]+:##; s#\.git$##'
}

REMOTE_CNB="${DWZ_REMOTE_CNB:-}"
REMOTE_GITHUB="${DWZ_REMOTE_GITHUB:-}"
REMOTE_GITEE="${DWZ_REMOTE_GITEE:-}"
[ -n "$REMOTE_CNB" ]    || REMOTE_CNB="$(detect_remote cnb.cool)"
[ -n "$REMOTE_GITHUB" ] || REMOTE_GITHUB="$(detect_remote github.com)"
[ -n "$REMOTE_GITEE" ]  || REMOTE_GITEE="$(detect_remote gitee.com)"

role_remote() { # $1 = cnb|github|gitee
  case "$1" in
    cnb)    printf '%s' "$REMOTE_CNB" ;;
    github) printf '%s' "$REMOTE_GITHUB" ;;
    gitee)  printf '%s' "$REMOTE_GITEE" ;;
  esac
}

git -C "$ROOT" rev-parse --git-dir >/dev/null 2>&1 \
  || { echo "[ERR] $ROOT 不是 git 仓库，发布校验无法进行" >&2; exit 2; }

# --- 1) 版本一致性 --------------------------------------------------------
log "[1/4] 版本一致性（package.json / openapi.json / CHANGELOG / tag）"

VERSION="$(pkg_version || true)"
[ -n "$VERSION" ] || err "读不到 frontend/package.json 的 version"
OPENAPI_VERSION="$(openapi_version || true)"
[ -n "$OPENAPI_VERSION" ] || err "读不到 openapi.json 的 info.version"

if [ -n "$VERSION" ] && [ -n "$OPENAPI_VERSION" ] && [ "$VERSION" != "$OPENAPI_VERSION" ]; then
  err "版本号不一致：frontend/package.json=$VERSION，openapi.json=$OPENAPI_VERSION"
fi
note "frontend/package.json = ${VERSION:-<缺失>}"
note "openapi.json info.version = ${OPENAPI_VERSION:-<缺失>}"

[ -n "$TAG" ] || TAG="v$VERSION"
if [ -n "$VERSION" ] && [ "$TAG" != "v$VERSION" ]; then
  err "tag $TAG 与版本号 v$VERSION 不一致（tag 必须形如 vX.Y.Z）"
fi
case "$TAG" in
  v[0-9]*) ;;
  *) err "tag $TAG 不符合 vX.Y.Z 形式" ;;
esac
note "目标 tag = $TAG"

NOTES="$(changelog_notes "$TAG" || true)"
if [ -z "$NOTES" ]; then
  err "CHANGELOG.md 缺少 $TAG 的版本段落（标题形如：## $TAG — YYYY-MM-DD）"
else
  note "CHANGELOG 段落 = $(printf '%s\n' "$NOTES" | wc -l | tr -d ' ') 行，首行：$(printf '%s\n' "$NOTES" | awk 'NR == 1 { print }')"
fi

TAG_COMMIT=""
if git -C "$ROOT" rev-parse -q --verify "refs/tags/$TAG" >/dev/null 2>&1; then
  TAG_TYPE="$(git -C "$ROOT" cat-file -t "refs/tags/$TAG")"
  if [ "$TAG_TYPE" != "tag" ]; then
    err "本地 $TAG 是轻量 tag（lightweight）：发布要求 annotated tag（git tag -a $TAG -m ...）"
  fi
  TAG_COMMIT="$(git -C "$ROOT" rev-parse -q --verify "refs/tags/$TAG^{commit}" || true)"
  note "本地 tag 对象 = $(git -C "$ROOT" rev-parse "refs/tags/$TAG")（类型 $TAG_TYPE），解引用 commit = ${TAG_COMMIT:-<无>}"
else
  warn "本地不存在 tag $TAG：只做远端核验（缺本地 tag 时无法推送发布标签）"
fi

# --- 2) 三远端一致性 ------------------------------------------------------
REF_MASTER=""; REF_TAGOBJ=""; REF_TAGCOMMIT=""; REF_ROLE=""

if [ "$LOCAL_ONLY" = 1 ]; then
  log "[2/4] 三远端一致性 —— 按 --local-only 跳过（只看本地）"
else
  log "[2/4] 三远端一致性（cnb / github / gitee 的 master + annotated tag）"

  R_MASTER=""; R_TAGOBJ=""; R_TAGCOMMIT=""
  read_remote_refs() { # $1 = 远端名或 URL；$2 = tag；结果写入 R_*
    local remote="$1" tag="$2" out
    R_MASTER=""; R_TAGOBJ=""; R_TAGCOMMIT=""
    out="$(git -C "$ROOT" ls-remote "$remote" refs/heads/master \
      "refs/tags/$tag" "refs/tags/$tag^{}" 2>/dev/null)" || return 1
    R_MASTER="$(printf '%s\n' "$out" | awk -v p='refs/heads/master' '$2 == p && !found { print $1; found = 1 }')"
    R_TAGOBJ="$(printf '%s\n' "$out" | awk -v p="refs/tags/$tag" '$2 == p && !found { print $1; found = 1 }')"
    R_TAGCOMMIT="$(printf '%s\n' "$out" | awk -v p="refs/tags/$tag^{}" '$2 == p && !found { print $1; found = 1 }')"
    return 0
  }

  for role in cnb github gitee; do
    remote="$(role_remote "$role")"
    if [ -z "$remote" ]; then
      skip "$role 远端缺失（git remote -v 里没有对应域名的远端；可用 DWZ_REMOTE_$(printf '%s' "$role" | tr '[:lower:]' '[:upper:]')=<远端名或 URL> 指定）"
      continue
    fi
    if ! read_remote_refs "$remote" "$TAG"; then
      err "[$role] ls-remote 失败（远端不可达或凭据缺失）：$remote"
      continue
    fi
    if [ -z "$R_MASTER" ]; then
      err "[$role] 远端没有 master 分支：$remote"
    fi
    if [ -z "$R_TAGOBJ" ] || [ -z "$R_TAGCOMMIT" ]; then
      if [ -n "$R_TAGOBJ" ]; then
        err "[$role] 远端 tag $TAG 不是 annotated tag（无 ^{} 解引用对象）：$remote"
      else
        err "[$role] 远端没有 tag $TAG：$remote"
      fi
    fi
    note "$role: master=${R_MASTER:-<无>} tag=${R_TAGOBJ:-<无>} commit=${R_TAGCOMMIT:-<无>}"

    if [ -z "$REF_ROLE" ]; then
      REF_ROLE="$role"; REF_MASTER="$R_MASTER"; REF_TAGOBJ="$R_TAGOBJ"; REF_TAGCOMMIT="$R_TAGCOMMIT"
    else
      [ "$R_MASTER" = "$REF_MASTER" ] \
        || err "[$role] master 与 $REF_ROLE 不一致：$R_MASTER != $REF_MASTER"
      [ "$R_TAGOBJ" = "$REF_TAGOBJ" ] \
        || err "[$role] tag 对象与 $REF_ROLE 不一致：$R_TAGOBJ != $REF_TAGOBJ"
      [ "$R_TAGCOMMIT" = "$REF_TAGCOMMIT" ] \
        || err "[$role] tag 解引用 commit 与 $REF_ROLE 不一致：$R_TAGCOMMIT != $REF_TAGCOMMIT"
    fi
  done

  if [ -n "$TAG_COMMIT" ] && [ -n "$REF_TAGCOMMIT" ] && [ "$TAG_COMMIT" != "$REF_TAGCOMMIT" ]; then
    err "本地 tag $TAG 的 commit（$TAG_COMMIT）与远端（$REF_TAGCOMMIT）不一致：本地 tag 需要重新推送"
  fi
  if [ -n "$REF_TAGCOMMIT" ] && [ -n "$REF_MASTER" ] && [ "$REF_TAGCOMMIT" != "$REF_MASTER" ]; then
    warn "tag $TAG 指向的 commit 不是 master 顶端（$REF_TAGCOMMIT != $REF_MASTER）：确认这是有意为之"
  fi
[ -n "$REF_ROLE" ] || warn "三个远端都没核验成功：发布前的远端一致性没有证据"
fi

RELEASE_SHA="${REF_TAGCOMMIT:-$TAG_COMMIT}"

# --- 3) CI 状态汇总 ------------------------------------------------------
log "[3/4] CI 状态汇总"

# 同一个 commit 的工作流可能跑过多次：只看每个工作流最近一次的结果，
# 历史失败只提示不算失败（否则一次旧失败会把后续发布永远钉死）。
# 输入：TSV 三列 = 工作流名 / 状态 / 结论，按时间倒序（最新在最前）。
summarize_runs() { # $1 = 平台标签；stdin = TSV
  local label="$1" total=0 failed=0 running=0
  local -A latest=()
  local name status conclusion
  while IFS=$'\t' read -r name status conclusion; do
    [ -n "$name" ] || continue
    total=$((total + 1))
    # 平台返回顺序即「最新在前」，第一次见到该工作流就是它最近一次的结果
    [ -z "${latest[$name]:-}" ] || continue
    latest[$name]="$status/$conclusion"
  done

  local verdict
  for name in "${!latest[@]}"; do
    verdict="${latest[$name]}"
    case "$verdict" in
      success/*) ;;
      */failure|*/timed_out|*/startup_failure|*/action_required)
        failed=$((failed + 1))
        err "$label 工作流「$name」最近一次运行失败（${verdict#*/}）" ;;
      completed/*) ;;
      *)
        running=$((running + 1)) ;;   # queued / in_progress / pending / cancel 等
    esac
  done

  if [ "$total" = 0 ]; then
    warn "$label：该 commit 还没有运行记录（刚推的分支/tag 属正常）"
    return 0
  fi
  note "$label：$total 次运行 / ${#latest[@]} 个工作流，最近一次失败 $failed、未完成 $running"
  [ "$running" = 0 ] || warn "$label 有 $running 个工作流尚未完成，发布前请确认结果"
  return 0
}

# 深度感知的 JSON 取值：只取嵌套深度为 $1 的对象里的 "$2" 字段（每行一个值）。
# CNB CLI 的 -v 输出是带缩进的 JSON，用 awk 数括号深度比 grep 字面量可靠
# （grep 会把 pipeline 里同名字段一起算进来）。
json_field_values() {
  awk -v want="$1" -v field="$2" '
    {
      if (depth == want) {
        key = "\"" field "\": "
        if (index($0, key) > 0) {
          v = $0
          sub("^[ \t]*\"" field "\"[ \t]*:[ \t]*", "", v)
          sub(/,$/, "", v)
          gsub(/^"|"$/, "", v)
          print v
        }
      }
      tmp = $0
      depth += gsub(/[{[]/, "&", tmp)
      tmp = $0
      depth -= gsub(/[}\]]/, "&", tmp)
    }'
}

ci_github() {
  local remote slug out
  remote="$(role_remote github)"
  if [ -z "$remote" ]; then skip "GitHub Actions 状态（无 github 远端）"; return 0; fi
  if ! command -v gh >/dev/null 2>&1; then
    skip "GitHub Actions 状态（未找到 gh CLI；装 gh 后重跑，或 gh run list --commit <sha> 手工复查）"
    return 0
  fi
  if [ -z "$RELEASE_SHA" ]; then skip "GitHub Actions 状态（没有可查询的 commit）"; return 0; fi
  slug="$(slug_from_url "$(remote_url "$remote")")"
  if ! out="$(gh run list --repo "$slug" --commit "$RELEASE_SHA" --limit 20 \
      --json workflowName,status,conclusion \
      --jq '.[] | [.workflowName, .status, .conclusion] | @tsv' 2>&1)"; then
    skip "GitHub Actions 状态（gh 查询失败：$(printf '%s' "$out" | awk 'NR == 1 { print }')）"
    return 0
  fi
  note "GitHub Actions 仓库：$slug@${RELEASE_SHA:0:8}"
  printf '%s\n' "$out" | summarize_runs "GitHub Actions"
  return 0
}

ci_cnb() {
  local remote slug out total=0 failed=0 running=0 i
  local -a st_arr sn_arr
  remote="$(role_remote cnb)"
  if [ -z "$remote" ]; then skip "CNB 构建状态（无 cnb 远端）"; return 0; fi
  if ! command -v cnb >/dev/null 2>&1; then
    skip "CNB 构建状态（未找到 cnb CLI；登录后 cnb build get-build-logs --repo <slug> --sha <sha> 可复查）"
    return 0
  fi
  if [ -z "$RELEASE_SHA" ]; then skip "CNB 构建状态（没有可查询的 commit）"; return 0; fi
  slug="$(slug_from_url "$(remote_url "$remote")")"
  if ! out="$(cnb build get-build-logs --repo "$slug" --sha "$RELEASE_SHA" \
      --page-size 20 -v 2>&1)"; then
    skip "CNB 构建状态（cnb 查询失败：$(printf '%s' "$out" | awk 'NR == 1 { print }')）"
    return 0
  fi
  if ! printf '%s\n' "$out" | grep -q '"status": 200'; then
    skip "CNB 构建状态（cnb 未返回成功响应，可能未登录或无权访问 $slug）"
    return 0
  fi
  # 构建记录的字段在 JSON 第 4 层（root > data > data[] > item）：取第 4 层的
  # "status" / "sn"，避免把 pipeline 级与顶层同名字段一起数进来。
  mapfile -t st_arr < <(printf '%s\n' "$out" | json_field_values 4 status)
  mapfile -t sn_arr < <(printf '%s\n' "$out" | json_field_values 4 sn)
  total="${#st_arr[@]}"
  if [ "$total" = 0 ]; then
    warn "CNB：$slug@${RELEASE_SHA:0:8} 还没有构建记录"
    return 0
  fi
  note "CNB 仓库：$slug@${RELEASE_SHA:0:8}（构建号 ${sn_arr[0]:-<无>} 起 $total 条）"
  # 列表按时间倒序，第一条即该 commit 最近一次构建的结论
  for ((i = 0; i < total; i++)); do
    case "${st_arr[$i]}" in
      success) ;;
      error)   failed=$((failed + 1)) ;;
      *)       running=$((running + 1)) ;;
    esac
  done
  note "CNB：$total 条构建记录，失败 $failed、未完成/已取消 $running；最近一次 = ${st_arr[0]}"
  case "${st_arr[0]}" in
    error) err "CNB 该 commit 最近一次构建失败（${sn_arr[0]:-未知构建号}）：用 cnb build get-build-stage / cnb build get-build-logs 复查" ;;
    success) ;;
    *) warn "CNB 该 commit 最近一次构建尚未完成（${st_arr[0]}），发布前请确认结果" ;;
  esac
  [ "$failed" = 0 ] || warn "CNB 该 commit 的历史构建里有 $failed 条失败（不影响本次结论，但值得回看）"
  return 0
}

if [ "$SKIP_CI" = 1 ]; then
  warn "按 --skip-ci 跳过 CI 状态汇总"
elif [ "$LOCAL_ONLY" = 1 ]; then
  warn "按 --local-only 跳过 CI 状态汇总"
else
  ci_github
  ci_cnb
fi

# --- 4) GitHub Release ---------------------------------------------------
log "[4/4] GitHub Release（$TAG）"

NOTES_FILE="$(mktemp)"
trap 'rm -f "$NOTES_FILE"' EXIT

if [ "$LOCAL_ONLY" = 1 ]; then
  warn "按 --local-only 跳过 GitHub Release 创建/更新"
elif [ "$SKIP_RELEASE" = 1 ]; then
  warn "按 --skip-release 跳过 GitHub Release 创建/更新"
else
  remote="$(role_remote github)"
  if [ -z "$remote" ]; then
    skip "GitHub Release（无 github 远端；可用 DWZ_REMOTE_GITHUB=<远端名或 URL> 指定）"
  elif ! command -v gh >/dev/null 2>&1; then
    if [ "$DRY_RUN" = 1 ]; then
      warn "未找到 gh CLI：dry-run 只打印将执行的动作，正式执行会失败（装 gh 或加 --skip-release）"
      [ -z "$NOTES" ] || printf '%s\n' "$NOTES" > "$NOTES_FILE"
      note "计划命令：gh release create $TAG --repo $(slug_from_url "$(remote_url "$remote")") --title $TAG --notes-file <CHANGELOG $TAG 段落> --verify-tag"
    else
      err "未找到 gh CLI，无法创建/更新 GitHub Release（安装 gh，或用 --skip-release 只做校验）"
    fi
  elif [ -z "$NOTES" ]; then
    err "CHANGELOG 缺少 $TAG 段落，拒绝用空说明创建 Release"
  else
    slug="$(slug_from_url "$(remote_url "$remote")")"
    printf '%s\n' "$NOTES" > "$NOTES_FILE"
    if gh release view "$TAG" --repo "$slug" >/dev/null 2>&1; then
      if [ "$DRY_RUN" = 1 ]; then
        note "Release $TAG 已存在 → 将更新说明：gh release edit $TAG --repo $slug --title $TAG --notes-file <CHANGELOG $TAG 段落>"
      else
        gh release edit "$TAG" --repo "$slug" --title "$TAG" --notes-file "$NOTES_FILE"
        note "已更新 GitHub Release $TAG（$slug）"
      fi
    else
      if [ "$DRY_RUN" = 1 ]; then
        note "Release $TAG 不存在 → 将创建：gh release create $TAG --repo $slug --title $TAG --notes-file <CHANGELOG $TAG 段落> --verify-tag"
      else
        gh release create "$TAG" --repo "$slug" --title "$TAG" --notes-file "$NOTES_FILE" --verify-tag
        note "已创建 GitHub Release $TAG（$slug）"
      fi
    fi
    note "发布说明取自 CHANGELOG.md 的 $TAG 段落（$(printf '%s\n' "$NOTES" | wc -l | tr -d ' ') 行）"
  fi
fi

# --- 摘要 ---------------------------------------------------------------
echo
log "发布校验摘要（$MODE_LABEL）"
note "tag: $TAG"
note "commit: ${RELEASE_SHA:-<未知>}"
note "远端: cnb=${REMOTE_CNB:-<无>} github=${REMOTE_GITHUB:-<无>} gitee=${REMOTE_GITEE:-<无>}"

if [ "$FAIL" != 0 ]; then
  printf '\n\033[1;31m发布校验失败（%s 项）\033[0m\n' "${#ERRORS[@]}" >&2
  for e in "${ERRORS[@]}"; do printf '  - %s\n' "$e" >&2; done
  exit 1
fi

if [ "$DRY_RUN" = 1 ]; then
  echo "全部校验通过（dry-run：未产生任何外部写入；去掉 --dry-run 即正式执行）"
else
  echo "全部校验通过，发布动作已完成"
fi
