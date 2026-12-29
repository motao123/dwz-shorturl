#!/usr/bin/env bash
# ============================================================
# 部署清单一致性门禁（#16）
#
# 断言 deploy/manifest.txt 与 deploy/docker/Dockerfile.web 的 COPY 列表
# 完全一致：多一个（清单里有但镜像没拷）或少一个（镜像拷了但清单没列）都失败。
#
# 为什么需要它：清单与 Dockerfile 是"同一份事实"的两处表达，人一定会改漏一处
# （这次就是 deploy.sh 与 Dockerfile.web 漂移）。把一致性交给 CI，比靠人记可靠。
#
# 用法：bash deploy/check_manifest.sh
# 退出码：0 一致；1 不一致（打印差异）；2 解析失败
# ============================================================
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
MANIFEST="$ROOT/deploy/manifest.txt"
DOCKERFILE="$ROOT/deploy/docker/Dockerfile.web"

[ -f "$MANIFEST" ]   || { echo "缺少 $MANIFEST" >&2; exit 2; }
[ -f "$DOCKERFILE" ] || { echo "缺少 $DOCKERFILE" >&2; exit 2; }

MAN_FILES="$(sed 's/#.*//' "$MANIFEST" | tr -d '\r' | sed 's/^[[:space:]]*//; s/[[:space:]]*$//' | grep -v '/$' | grep -v '^$' | sort)"
MAN_DIRS="$(sed 's/#.*//' "$MANIFEST" | tr -d '\r' | sed 's/^[[:space:]]*//; s/[[:space:]]*$//' | grep '/$' | sed 's:/$::' | grep -v '^$' | sort)"

# Dockerfile.web 里前台文件的 COPY 行：以 .html/.txt/.webmanifest 结尾、
# 目标是 /var/www/dwz/ 的那一行。
DK_FILES="$(grep -E '^COPY .*[.](php|html|txt|webmanifest)[[:space:]]+/var/www/dwz/$' "$DOCKERFILE" \
  | sed -E 's/^COPY //; s/ [^ ]+$//' | tr ' ' '\n' | grep -v '^$' | sort)"

# 目录 COPY：`COPY xxx/ /var/www/dwz/xxx/`
DK_DIRS="$(grep -E '^COPY [A-Za-z0-9_.-]+/ /var/www/dwz/[A-Za-z0-9_.-]+/$' "$DOCKERFILE" \
  | sed -E 's/^COPY ([A-Za-z0-9_.-]+)\/ .*/\1/' | sort)"

fail=0

if [ "$MAN_FILES" != "$DK_FILES" ]; then
  echo "文件清单不一致：deploy/manifest.txt vs deploy/docker/Dockerfile.web" >&2
  diff <(printf '%s\n' "$MAN_FILES") <(printf '%s\n' "$DK_FILES") >&2 || true
  fail=1
fi

if [ "$MAN_DIRS" != "$DK_DIRS" ]; then
  echo "目录清单不一致：deploy/manifest.txt vs deploy/docker/Dockerfile.web" >&2
  diff <(printf '%s\n' "$MAN_DIRS") <(printf '%s\n' "$DK_DIRS") >&2 || true
  fail=1
fi

# deploy.sh 必须真的读清单，而不是退回手写列表（防回退）。
if ! grep -q 'deploy/manifest.txt' "$ROOT/deploy.sh"; then
  echo "deploy.sh 未引用 deploy/manifest.txt（部署清单必须单一来源）" >&2
  fail=1
fi

# 违规词库（#11）：v1.29 单栈化后由 Go 后端 go:embed 编进二进制，不再通过
# web 根或 /etc/dwz 分发；这里断言唯一来源仍在且确实被 Go 内嵌，防止有人
# 把 embed 改成运行时读文件（那会让公开入口的合规拦截静默降级）。
RULES_SRC="backend/internal/pkg/data/violation_rules.json"
if [ ! -f "$ROOT/$RULES_SRC" ]; then
  echo "违规词库源文件不存在：$RULES_SRC" >&2
  fail=1
fi
if ! grep -q 'go:embed data/violation_rules.json' "$ROOT/backend/internal/pkg/violation.go"; then
  echo "backend/internal/pkg/violation.go 未内嵌违规词库（go:embed data/violation_rules.json）" >&2
  fail=1
fi

# 运行时不得内嵌上游维护者的域名（#20）。这类值一旦出现在默认配置、外发邮件、
# 建库脚本或示例里，每一个下游部署都会把自己的用户送到作者的域上——
# public.base_url 的默认值与续期邮件里的会员中心链接都栽过。
# docs/ 与 site/ 是作者本人的文档与产品站，不在禁止之列。
# 用 -F 是按字面匹配：`.` 在正则里是通配符，会把公共库名 `1_xk7_cn` 也算命中，
# 而那个下划线标识符改名等于给存量部署做一次建库迁移，属另一回事（另立条目跟踪）。
UPSTREAM_HOST="1.xk7.cn"
HITS="$(grep -rlFI --exclude-dir=node_modules --exclude-dir=.git --exclude-dir=docs \
  --exclude-dir=site --exclude-dir=.zcode --exclude-dir=dist --exclude-dir=vendor \
  --exclude='*_test.go' --exclude='*.md' --exclude='check_manifest.sh' \
  -- "$UPSTREAM_HOST" "$ROOT" 2>/dev/null || true)"
if [ -n "$HITS" ]; then
  echo "运行时文件里仍出现上游维护者域名 $UPSTREAM_HOST（#20），请改为配置驱动或中性占位：" >&2
  printf '  %s\n' $HITS >&2
  fail=1
fi

if [ "$fail" -ne 0 ]; then
  echo "部署清单一致性检查失败" >&2
  exit 1
fi

echo "部署清单一致性检查通过（文件 $(printf '%s\n' "$MAN_FILES" | wc -l | tr -d ' ') 个，目录 $(printf '%s\n' "$MAN_DIRS" | wc -l | tr -d ' ') 个）"

# ------------------------------------------------------------
# 流水线 stage 缩进一致性（防回退）
#
# 背景：PR #48 期间，`.cnb.yml` 里「部署脚本与清单门禁」stage 整个被缩进成了
# 演练 stage 的续行 —— YAML 仍能解析（内容被当成上一条 script 的字符串），
# 但这条门禁**从来没有真正跑过**，shellcheck / 清单一致性断言全部形同虚设，
# 且平台校验器不报错。
#
# 断言方式：取所有 stage 名（缩进 > 4 的 `- name:` 行）的缩进宽度，必须唯一。
# 流水线名（缩进 4）与 stage（缩进 8）是两种合法层级，所以只比较 >4 的那组；
# 同一组内出现两种宽度即说明有条目被意外缩进（多为被续行吞并），直接失败。
# ------------------------------------------------------------
CNB_YML="$ROOT/.cnb.yml"
if [ -f "$CNB_YML" ]; then
  widths="$(grep -E '^[[:space:]]*- name: ' "$CNB_YML" \
    | sed -E 's/^( *)- name: .*/\1/' \
    | awk '{print length}' \
    | awk '$1 > 4' \
    | sort -u)"
  width_count="$(printf '%s\n' "$widths" | grep -c . || true)"
  if [ "$width_count" -gt 1 ]; then
    echo ".cnb.yml 中 stage（'- name:'）存在多种缩进宽度，可能有 stage 被误缩进成续行：" >&2
    grep -nE '^[[:space:]]*- name: ' "$CNB_YML" >&2
    fail=1
  fi
fi

if [ "$fail" -ne 0 ]; then
  echo "部署门禁检查失败" >&2
  exit 1
fi

echo "流水线 stage 缩进一致性检查通过"

# ------------------------------------------------------------
# 浏览器回归 stage 必须自带 playwright 包（防回退）
#
# 背景：PR #80 的 test-gate 红在 `ModuleNotFoundError: No module named 'playwright'` ——
# CNB 用的 `mcr.microsoft.com/playwright/python` 镜像官方文档写明**只含浏览器与系统
# 依赖，不含 Python 包**，stage 直接 `python3 tests/ui/browser_regression.py` 必崩。
# 断言两处（PR 与 master）都有同版本的 pip 安装行，且装的是镜像标签对应的版本：
# 版本不一致时 playwright 会去 /ms-playwright 找不存在的浏览器 revision 而报
# `Executable doesn't exist`，所以版本必须一起校验。
# ------------------------------------------------------------
if [ -f "$CNB_YML" ]; then
  pip_n=$(grep -cE '^[[:space:]]*python3 -m pip install .*playwright==' "$CNB_YML" || true)
  if [ "$pip_n" -ne 2 ]; then
    echo ".cnb.yml 中「浏览器回归与 axe 无障碍门禁」stage 应在 PR 与 master 各装一次 playwright 包，实际 $pip_n 处" >&2
    echo "  （playwright/python 镜像不含 Python 包，不装就 ModuleNotFoundError）" >&2
    fail=1
  fi
  img_ver=$(grep -oE 'playwright/python:v[0-9.]+-noble' "$CNB_YML" | sed -E 's/.*v([0-9.]+)-noble/\1/' | sort -u)
  pip_ver=$(grep -oE 'playwright==[0-9.]+' "$CNB_YML" | sed -E 's/playwright==//' | sort -u)
  if [ -n "$img_ver" ] && [ "$img_ver" != "$pip_ver" ]; then
    echo "playwright 包版本与镜像标签不一致：镜像 $img_ver，pip 安装 $pip_ver" >&2
    echo "  （版本不一致 → 去找不存在的浏览器 revision → Executable doesn't exist）" >&2
    fail=1
  fi
fi

if [ "$fail" -ne 0 ]; then
  echo "部署门禁检查失败" >&2
  exit 1
fi

echo "浏览器回归 playwright 包安装检查通过"

# ------------------------------------------------------------
# 演练镜像能力与脚本依赖的一致性（防回退）
#
# 背景：deploy/backup.sh 的旧档轮转用 `find ... -printf '%T@ %p\n'` 按 mtime 取
# 最近 KEEP 份，而 Alpine（drill 镜像基镜像）自带的 BusyBox `find` **不实现
# `-printf`** —— 缺 GNU findutils 时这一步 `find: unrecognized: -printf` 并以 1
# 退出，让一份已经备份成功的运行整体判失败。这类"脚本用到了镜像里没有的能力"
# 属于静默事故，人工记不住，所以在这里按能力对映断言：
#   backup.sh 里出现真正的 `find ... -printf` 调用 ⇒ drill 镜像必须装 findutils。
#
# 判断按**逻辑行**做：先把 `\` 续行拼起来、去掉整行注释。否则
#   find "$DIR" ... \
#     -printf '%T@ %p\n'
# 这种写法里 `-printf` 与 `find` 不在同一物理行，断言会漏判成"没用到"而形同虚设。
#
# 用 awk 而不是 grep 正则：`\`、`-printf` 里的 `-`、以及中英文混排的 grep 行为
# 在不同 busybox/GNU 实现下不一致，第一版就是这么写废的。awk 按字段判断最稳。
# ------------------------------------------------------------
BACKUP_SH="$ROOT/deploy/backup.sh"
DRILL_DOCKERFILE="$ROOT/deploy/docker/drill/Dockerfile"
if [ -f "$BACKUP_SH" ] && [ -f "$DRILL_DOCKERFILE" ]; then
  # 逻辑行里是否出现 "find ... -printf"：awk 先拼续行、扔注释，再看同一行内
  # 是否同时有字段 find 与 -printf（find 在 -printf 之前）。
  uses_find_printf="$(
    awk '
      { line = $0; sub(/[ \t]+$/, "", line) }
      pending != "" { line = pending " " line; pending = "" }
      line ~ /\\$/ { sub(/\\$/, "", line); pending = line; next }
      line ~ /^[ \t]*#/ { next }
      { n = split(line, f, /[ \t]+/); fi = 0; pi = 0
        for (i = 1; i <= n; i++) {
          if (f[i] == "find") fi = i
          if (f[i] == "-printf" && pi == 0) pi = i
        }
        if (fi > 0 && pi > fi) { print FILENAME ": " line; found = 1 }
      }
      END { exit(found ? 0 : 1) }
    ' "$BACKUP_SH" 2>/dev/null || true
  )"
  if [ -n "$uses_find_printf" ]; then
    # `apk add` 那一行（含续行）里必须出现 findutils。
    has_findutils="$(
      awk '/^[ \t]*RUN[ \t]+apk add/ { print; exit }' "$DRILL_DOCKERFILE" 2>/dev/null
    )"
    case "$has_findutils" in
      *findutils*) ;;
      *)
        echo "deploy/backup.sh 以 find -printf 轮转旧档，但 drill 镜像未安装 findutils：" >&2
        echo "  Alpine 的 BusyBox find 不支持 -printf（find: unrecognized: -printf），" >&2
        echo "  会让演练在 backup.sh 里以非 0 退出。见 $DRILL_DOCKERFILE" >&2
        printf '%s\n' "$uses_find_printf" >&2
        fail=1
        ;;
    esac
  fi
fi

# --- 内部文档入库门禁的自证（防它被改松、也防它误伤源码） ---------------------
# 这道门禁自己就是"曾经形同虚设"的受害者：上一版把关键词 pattern 直接作用于
# git ls-files 全集，结果后台"操作审计日志"功能的 audit.go / AuditLogList.vue
# 全部命中，门禁在自己的主干上直接红。所以正反两个方向都要断言，缺一个都不算修好。
DOCS_GUARD="$ROOT/deploy/check_internal_docs.sh"
CNB_YML="$ROOT/.cnb.yml"

if [ ! -f "$DOCS_GUARD" ]; then
  echo "缺少内部文档入库门禁脚本：$DOCS_GUARD" >&2
  fail=1
elif [ ! -f "$CNB_YML" ]; then
  echo "找不到 $CNB_YML，无法断言门禁已接线" >&2
  fail=1
else
  # 只数"作为命令被调用"的那一行。用子串匹配会把 shellcheck 文件清单、
  # 以及注释里提到脚本名的地方一起算进来（实测：子串匹配数出 4，真调用只有 2）。
  calls=$(grep -c '^[[:space:]]*sh deploy/check_internal_docs\.sh[[:space:]]*$' "$CNB_YML" || true)
  if [ "$calls" -ne 2 ]; then
    echo "内部文档门禁应在 .cnb.yml 的两处 stage 被调用，实际 $calls 处：" >&2
    echo "  只接一处 = 另一条流水线照常放行。" >&2
    fail=1
  fi

  # 反向：当前仓库真值必须通过。
  if ! sh "$DOCS_GUARD" >/dev/null 2>&1; then
    echo "内部文档门禁在**当前仓库自身**上失败，说明它开始误伤正常文件：" >&2
    sh "$DOCS_GUARD" >&2 || true
    fail=1
  fi

  # 正向：受控文档必须被拒。少拒一个 = 门禁静默失效，而 CI 仍然全绿。
  for leaked in \
    "docs/AUDIT_2026-09.md" \
    "AUDIT_REPORT.md" \
    "notes/verification-2026-09.md" \
    "site/SECURITY_SCAN.txt" \
    "x/THREAT_MODEL.pdf"
  do
    if printf '%s\n' "$leaked" | sh "$DOCS_GUARD" - >/dev/null 2>&1; then
      echo "内部文档门禁放过了应被拒绝的路径：$leaked" >&2
      fail=1
    fi
  done

  # 误伤回归：源码与公开公告文档必须放行（这几个文件的存在本身就是门禁的用途）。
  if ! printf '%s\n' \
      "backend/internal/handler/audit.go" \
      "backend/internal/service/audit_test.go" \
      "frontend/src/views/audit/AuditLogList.vue" \
      "SECURITY.md" "CHANGELOG.md" "README.md" \
      | sh "$DOCS_GUARD" - >/dev/null 2>&1; then
    echo "内部文档门禁误伤了源码/公开文档（它只该管 docs/ 与含敏感词的文档类后缀）" >&2
    fail=1
  fi
fi

# --- 敏感词单一真源的一致性（防四处副本再次漂移） ---------------------------
# 起因：这份 pattern 曾同时在门禁脚本、.gitignore、.dockerignore、.scanignore
# 各写一份，其中 .gitignore 只写了 `docs/`，比门禁窄。于是"把 docs/ 里的文件
# 改名挪到根目录"本地不拦、只有 CI 事后才红 —— 而改名/换目录正是那次泄露的绕过形状。
# 真源收进 deploy/internal_docs_pattern 后，这里断言：
#   1) 门禁脚本本身不再内联 pattern（否则真源形同虚设）；
#   2) .gitignore 对每个敏感词 × 每个文档后缀都有对应 glob（与门禁判定口径一致）；
#   3) .gitignore 不得出现"裸关键词"glob（无后缀），否则会连源码一起忽略
#      （audit.go / AuditLogList.vue 就是这么被误伤的，上一版踩过）；
#   4) .dockerignore 与 .scanignore 引用了真源文件名（文档性同步）。
PATTERN_FILE="$ROOT/deploy/internal_docs_pattern"
GITIGNORE="$ROOT/.gitignore"
DOCKERIGNORE="$ROOT/.dockerignore"
SCANIGNORE="$ROOT/.scanignore"

# 与 check_internal_docs.sh 保持同一份"文档后缀"清单。
DOC_EXTS="md txt rst pdf docx"

# 把敏感词转成大小写不敏感的 glob 片段：AUDIT -> [Aa][Uu][Dd][Ii][Tt]
word_to_glob() {
  printf '%s' "$1" | awk '{
    out = ""
    n = length($0)
    for (i = 1; i <= n; i++) {
      c = substr($0, i, 1)
      if (c == "_") { out = out "_" }
      else if (c ~ /[A-Za-z]/) { out = out "[" toupper(c) tolower(c) "]" }
      else { out = out c }
    }
    print out
  }'
}

if [ ! -f "$PATTERN_FILE" ]; then
  echo "缺少敏感词真源：$PATTERN_FILE" >&2
  fail=1
else
  # 1) 门禁脚本不得再内联 pattern（真源唯一）。
  if grep -qE '(^|[^_])PATTERN='"'"'[A-Z]' "$DOCS_GUARD"; then
    echo "deploy/check_internal_docs.sh 仍内联 pattern，应从 $PATTERN_FILE 读取" >&2
    fail=1
  fi

  PATTERN="$(grep -vE '^[[:space:]]*(#|$)' "$PATTERN_FILE" | head -n 1)"
  if [ -z "$PATTERN" ]; then
    echo "敏感词真源 $PATTERN_FILE 没有有效的 pattern 行" >&2
    fail=1
  fi
fi

# 2) .gitignore 必须对每个敏感词 × 每个文档后缀都有 glob。
if [ -f "$GITIGNORE" ] && [ -n "${PATTERN:-}" ]; then
  OLD_IFS="$IFS"
  IFS='|'
  for word in $PATTERN; do
    IFS="$OLD_IFS"
    glob="$(word_to_glob "$word")"
    for ext in $DOC_EXTS; do
      if ! grep -qF "*${glob}*.${ext}" "$GITIGNORE"; then
        echo ".gitignore 未覆盖「${word} × .${ext}」：改名/换目录可绕过入库门禁" >&2
        echo "  期望含模式：*${glob}*.${ext}   （真源：deploy/internal_docs_pattern）" >&2
        fail=1
      fi
    done
    # 3) 禁止裸关键词 glob：整行恰好是 *<glob>*（不带 .后缀）的那种。
    #    它是源码误伤源（audit_new_test.go / views/audit/NewPage.vue 会被忽略）。
    #    用固定字符串整行比较，避免 glob 里的 [ ] 被当成正则字符类。
    if grep -qxF "*${glob}*" "$GITIGNORE"; then
      echo ".gitignore 存在裸关键词 glob：*${glob}* —— 会连源码一起忽略，必须带文档后缀" >&2
      fail=1
    fi
    IFS='|'
  done
  IFS="$OLD_IFS"
fi

# 4) 忽略文件必须点到真源，避免"下一份副本"再次无声明地出现。
for f in "$DOCKERIGNORE" "$SCANIGNORE"; do
  [ -f "$f" ] || continue
  if ! grep -q 'internal_docs_pattern' "$f"; then
    echo "$f 未引用敏感词真源 deploy/internal_docs_pattern" >&2
    fail=1
  fi
done

# ------------------------------------------------------------
# 「真实迁移顺序」门禁的接线断言（F9）
#
# F3 之所以漏到生产，是因为旧验证流水线按写死的顺序 mysql < 各个文件 —— 顺序
# 错了看不出来。新门禁把顺序交还给迁移注册表，但**接线本身也会被改掉**：
# 只接一条流水线、或者 Go 阶段没编出 migrate 二进制，门禁就会退化成摆设。
# 这里钉住三件事：两条流水线都调用、脚本本身存在、Go 阶段真的构建了它。
# ------------------------------------------------------------
MIGRATE_DRILL="deploy/ci_migrate_drill.sh"
if [ ! -f "$ROOT/$MIGRATE_DRILL" ]; then
  echo "缺少 $MIGRATE_DRILL（真实迁移顺序门禁）" >&2
  fail=1
elif [ -f "$CNB_YML" ]; then
  calls=$(grep -cE '^[[:space:]]*bash[[:space:]]+deploy/ci_migrate_drill\.sh[[:space:]]*$' "$CNB_YML" || true)
  if [ "$calls" -ne 2 ]; then
    echo ".cnb.yml 中调用 $MIGRATE_DRILL 的 stage 应为 2 个（PR 与 master 都需覆盖），实际 $calls 个" >&2
    fail=1
  fi
  if ! grep -qE '^[[:space:]]*CGO_ENABLED=0 go build -o \.\./verify-bin/migrate \./cmd/migrate[[:space:]]*$' "$CNB_YML"; then
    echo ".cnb.yml 的 Go 阶段未构建 verify-bin/migrate：迁移门禁会因缺二进制而无法执行" >&2
    fail=1
  fi
  # verify/p1p2 也必须走同一个 migrate：流水线里手工 mysql < 各迁移文件会
  # 把顺序写死回脚本，F3 那类顺序错误就会被掩盖。
  if grep -qE '^[[:space:]]*\$MYSQL[[:space:]]*<[[:space:]]*backend/migrations/' "$CNB_YML"; then
    echo ".cnb.yml 仍在手工 mysql < backend/migrations/*.sql：验证流水线必须改用 cmd/migrate" >&2
    fail=1
  fi
  # v1.29 单栈化：全量迁移（含 php/*.sql 与 Go 原生 legacy_schema）已不再需要
  # PHP 解释器，drill 镜像也不应再安装 php83（避免为已删除的运行时保留依赖）。
  if [ -f "$DRILL_DOCKERFILE" ] && grep -qE '^[[:space:]]*RUN[^#]*apk add[^#]*php83' "$DRILL_DOCKERFILE"; then
    echo "$DRILL_DOCKERFILE 仍安装 php83：迁移工具已不依赖 PHP，单栈镜像不应保留 PHP 运行时" >&2
    fail=1
  fi
fi

# ------------------------------------------------------------
# 发布流程自动化的接线断言（P3-6）
#
# 发布脚本的两个判断最容易"改着改着就没了"：
#   1) dry-run 必须不产生外部写入 —— 否则本地演练会真的建 Release；
#   2) tag 的 annotated 判定必须真的查 ^{} 解引用 —— 否则轻量 tag 会被放过，
#      而轻量 tag 在 GitHub Release 与 tag 归属上都会出问题。
# 另外 release_drill.sh 要真的在两个平台的门禁里都跑（GitHub 侧
# test-gate.yml 的 deploy-gate + CNB 侧两处 deploy-gate stage），
# 只接一处 = 另一条流水线照常放行。
#
# v1.34 发布门禁：tag 发布的唯一自动入口是 release-pipeline.yml
# （e2e → publish → release 串行）。子工作流不得再监听 push tag，
# 否则 E2E 失败仍会产出镜像/Release——本段同时钉住这条接线。
# ------------------------------------------------------------
RELEASE_SH="$ROOT/deploy/release.sh"
RELEASE_DRILL="$ROOT/deploy/release_drill.sh"
RELEASE_WF="$ROOT/.github/workflows/release.yml"
RELEASE_PIPELINE_WF="$ROOT/.github/workflows/release-pipeline.yml"
E2E_WF="$ROOT/.github/workflows/e2e.yml"
DOCKER_PUBLISH_WF="$ROOT/.github/workflows/docker-publish.yml"
GH_TEST_GATE="$ROOT/.github/workflows/test-gate.yml"

for f in "$RELEASE_SH" "$RELEASE_DRILL" "$RELEASE_WF" "$RELEASE_PIPELINE_WF" "$E2E_WF" "$DOCKER_PUBLISH_WF"; do
  [ -f "$f" ] || { echo "缺少 P3-6 发布流程文件：$f" >&2; fail=1; }
done

if [ -f "$RELEASE_SH" ]; then
  # 1) 必须有 dry-run 闸门：gh release create/edit 只在 DRY_RUN=0 时才放行。
  grep -qE '^DRY_RUN=0$' "$RELEASE_SH"     || { echo "deploy/release.sh 未定义 DRY_RUN 开关（--dry-run 是发布脚本的硬要求）" >&2; fail=1; }
  if ! grep -qE 'if \[ "\$DRY_RUN" = 1 \]' "$RELEASE_SH"; then
    echo "deploy/release.sh 未在写动作前判断 DRY_RUN：dry-run 可能真的创建 Release" >&2
    fail=1
  fi
  # 2) annotated tag 判定：必须读 ^{} 解引用（本地与远端各一份）。
  grep -qF '^{commit}' "$RELEASE_SH"     || { echo "deploy/release.sh 未做 tag ^{commit} 解引用：annotated tag 判定会失效" >&2; fail=1; }
  grep -qF 'refs/tags/$tag^{}' "$RELEASE_SH"     || { echo "deploy/release.sh 未读远端 refs/tags/<tag>^{}：轻量 tag 会被静默放过" >&2; fail=1; }
  # 3) 不得内联令牌（凭据一律来自 gh / cnb / git 自身）。
  if grep -nE 'ghp_|gho_|GITHUB_TOKEN=[A-Za-z0-9]|Authorization: *Bearer +[A-Za-z0-9]' "$RELEASE_SH" "$RELEASE_WF" 2>/dev/null; then
    echo "发布脚本/工作流里出现硬编码令牌：凭据必须来自 gh / cnb / git 或 secrets" >&2
    fail=1
  fi
  # 4) 发布说明必须来自 CHANGELOG（单一真源），不得在脚本里另写一份。
  grep -q 'CHANGELOG.md' "$RELEASE_SH"     || { echo "deploy/release.sh 未从 CHANGELOG.md 取发布说明" >&2; fail=1; }
fi

if [ -f "$RELEASE_WF" ]; then
  # v1.34：release.yml 不再监听 push tag，必须可被 release-pipeline 以
  # workflow_call 串行调用，并保留 workflow_dispatch 作为只读演练入口。
  grep -qE '^  workflow_call:$' "$RELEASE_WF"     || { echo ".github/workflows/release.yml 未声明 workflow_call（无法被 release-pipeline 串行调用）" >&2; fail=1; }
  grep -qE '^  workflow_dispatch:$' "$RELEASE_WF"     || { echo ".github/workflows/release.yml 缺少 workflow_dispatch 演练入口" >&2; fail=1; }
  if grep -qE '^  push:$' "$RELEASE_WF"; then
    echo ".github/workflows/release.yml 不得再监听 push tag：tag 发布必须经 release-pipeline 串行门禁" >&2
    fail=1
  fi
  # 真正写 Release 只能由 release-pipeline 显式传 publish_release=true 控制。
  # 注意：可复用工作流里的 github.event_name 是调用方事件（push），不是
  # workflow_call；这里钉住显式输入条件，确保手动 dispatch（无该输入）只演练。
  grep -qF 'if: inputs.publish_release == true' "$RELEASE_WF" \
    || { echo ".github/workflows/release.yml 未用显式输入 publish_release 控制正式发布（手动 dispatch 必须只演练）" >&2; fail=1; }
  # 发布 Release 需要 contents: write；缺了这一步会在最后一步 403。
  grep -qE '^  contents: write$' "$RELEASE_WF"     || { echo ".github/workflows/release.yml 缺少 permissions: contents: write（创建 Release 会 403）" >&2; fail=1; }
  # 必须取全历史，否则本地读不出 annotated tag 对象。
  grep -qE '^          fetch-depth: 0$' "$RELEASE_WF"     || { echo ".github/workflows/release.yml 未设 fetch-depth: 0：annotated tag 类型判不出来" >&2; fail=1; }
  # 说明一律走 --print-notes（tag 与 package.json 版本一致性同时被校验）。
  grep -qF -- '--print-notes' "$RELEASE_WF"     || { echo ".github/workflows/release.yml 未用 deploy/release.sh --print-notes 提取发布说明" >&2; fail=1; }
  # checkout 按 tag 触发时可能只落轻量本地 tag：必须从 origin 按 refspec 把 tag 对象拉回来。
  grep -qF 'git fetch --force --no-tags origin "+refs/tags/$RELEASE_TAG:refs/tags/$RELEASE_TAG"' "$RELEASE_WF" \
    || { echo ".github/workflows/release.yml 未从 origin 重新拉取 annotated tag 对象：tag 触发时自检会误判为轻量 tag" >&2; fail=1; }
fi

if [ -f "$RELEASE_PIPELINE_WF" ]; then
  # tag v* 推送必须是唯一自动入口，否则"发布自动化"退化成手工点按钮。
  if ! { grep -qE '^  push:$' "$RELEASE_PIPELINE_WF" && grep -qE "^      - 'v\*'\$" "$RELEASE_PIPELINE_WF"; }; then
    echo ".github/workflows/release-pipeline.yml 未在 push tag 'v*' 时触发" >&2
    fail=1
  fi
  # E2E → 镜像 → Release 必须串行：调用关系与 needs 缺一不可。
  grep -qF 'uses: ./.github/workflows/e2e.yml' "$RELEASE_PIPELINE_WF" \
    || { echo ".github/workflows/release-pipeline.yml 未调用 e2e.yml" >&2; fail=1; }
  grep -qF 'uses: ./.github/workflows/docker-publish.yml' "$RELEASE_PIPELINE_WF" \
    || { echo ".github/workflows/release-pipeline.yml 未调用 docker-publish.yml" >&2; fail=1; }
  grep -qF 'uses: ./.github/workflows/release.yml' "$RELEASE_PIPELINE_WF" \
    || { echo ".github/workflows/release-pipeline.yml 未调用 release.yml" >&2; fail=1; }
  grep -qE '^    needs: e2e$' "$RELEASE_PIPELINE_WF" \
    || { echo ".github/workflows/release-pipeline.yml 的 publish 缺少 needs: e2e（镜像必须等 E2E 通过）" >&2; fail=1; }
  grep -qE '^    needs: publish$' "$RELEASE_PIPELINE_WF" \
    || { echo ".github/workflows/release-pipeline.yml 的 release 缺少 needs: publish（Release 必须等镜像发布成功）" >&2; fail=1; }
  grep -qF 'publish_release: true' "$RELEASE_PIPELINE_WF" \
    || { echo ".github/workflows/release-pipeline.yml 未向 release.yml 显式传 publish_release: true" >&2; fail=1; }
  grep -qE '^  cancel-in-progress: false$' "$RELEASE_PIPELINE_WF" \
    || { echo ".github/workflows/release-pipeline.yml 同一 tag 的发布必须串行（cancel-in-progress: false）" >&2; fail=1; }
fi

# 三个子工作流不得再监听 push tag（否则可绕过 release-pipeline 直接产出镜像/Release）。
for wf in "$E2E_WF" "$DOCKER_PUBLISH_WF" "$RELEASE_WF"; do
  if [ -f "$wf" ] && grep -qE '^  push:$' "$wf"; then
    echo "$wf 不得再监听 push tag：只能经 release-pipeline 串行调用，避免绕过 E2E 门禁" >&2
    fail=1
  fi
done

# 5) release.sh 的 dry-run 与本地预检要真的在 CI 里跑（两个平台各至少一处）。
if [ -f "$CNB_YML" ]; then
  n_cnb=$(grep -cE '^[[:space:]]*bash[[:space:]]+deploy/release_drill\.sh[[:space:]]*$' "$CNB_YML" || true)
  [ "$n_cnb" -eq 2 ]     || { echo ".cnb.yml 中调用 deploy/release_drill.sh 的 stage 应为 2 个（PR 与 master 都要覆盖），实际 $n_cnb 个" >&2; fail=1; }
  n_dry=$(grep -cE '^[[:space:]]*bash[[:space:]]+deploy/release\.sh[[:space:]]+--local-only[[:space:]]+--dry-run[[:space:]]*$' "$CNB_YML" || true)
  [ "$n_dry" -eq 2 ]     || { echo ".cnb.yml 中 deploy/release.sh --local-only --dry-run 预检应为 2 处，实际 $n_dry 处" >&2; fail=1; }
fi
if [ -f "$GH_TEST_GATE" ]; then
  grep -qF 'deploy/release_drill.sh' "$GH_TEST_GATE"     || { echo ".github/workflows/test-gate.yml 未运行 deploy/release_drill.sh（GitHub 侧门禁与 CNB 不对等）" >&2; fail=1; }
fi

if [ "$fail" -ne 0 ]; then
  echo "部署门禁检查失败" >&2
  exit 1
fi

echo "演练镜像能力与脚本依赖一致性检查通过"
echo "发布流程自动化接线检查通过（dry-run 闸门 / annotated tag 解引用 / tag→E2E→镜像→Release 串行门禁 / 双平台演练）"
