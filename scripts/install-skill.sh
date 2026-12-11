#!/usr/bin/env sh
set -eu

CHECK_ONLY=0
if [ "${1:-}" = "--check-only" ]; then
  CHECK_ONLY=1
fi

INSTALL_DIR="${INSTALL_DIR:-$HOME/.local/bin}"
BINARY="${BINARY:-./bin/disklens}"
SKILL_SRC="${SKILL_SRC:-skills/disklens/SKILL.md}"
SKILL_DIRS="${SKILL_DIRS:-$HOME/.agents/skills/disklens}"
SKILL_MODE="${SKILL_MODE:-copy}"
SKILL_CHECK_PATHS="${SKILL_CHECK_PATHS:-}"

resolve_bin() {
  if [ -x "$INSTALL_DIR/disklens" ]; then
    printf '%s\n' "$INSTALL_DIR/disklens"
  elif [ -x "$BINARY" ]; then
    printf '%s\n' "$BINARY"
  fi
}

BIN="$(resolve_bin || true)"

sync_dirs() {
  case "$SKILL_MODE" in
    copy|link) ;;
    *)
      echo "错误: SKILL_MODE 仅支持 copy 或 link（当前: $SKILL_MODE）" >&2
      exit 1
      ;;
  esac

  for dir in $SKILL_DIRS; do
    mkdir -p "$dir"
    if [ "$SKILL_MODE" = "link" ]; then
      ln -sf "$SKILL_SRC" "$dir/SKILL.md"
      echo "已软链 Skill: $dir/SKILL.md -> $SKILL_SRC"
    else
      rm -f "$dir/SKILL.md"
      install -m 0644 "$SKILL_SRC" "$dir/SKILL.md"
      echo "已复制 Skill: $dir/SKILL.md"
    fi
    if [ -n "$BIN" ]; then
      "$BIN" skill check "$dir/SKILL.md"
    fi
  done
}

check_drift() {
  if [ -z "$BIN" ]; then
    echo "提示: 尚未找到已构建的 disklens 二进制，已跳过 skill check 校验（可运行 make install-all）。"
    return
  fi

  echo "正在执行本机常见 Skill 路径只读漂移巡检..."
  drifted=0
  checked=0
  for p in $SKILL_CHECK_PATHS; do
    [ -f "$p" ] || continue
    checked=$((checked + 1))
    if "$BIN" skill check "$p" >/dev/null 2>&1; then
      echo "  [一致] $p"
    else
      echo "  [漂移] $p 与当前 CLI 内嵌版本不一致（仅只读提示，未自动覆盖）"
      drifted=1
    fi
  done

  if [ "$checked" -eq 0 ]; then
    echo "  （未发现常见路径下的 Skill 副本）"
  elif [ "$drifted" -ne 0 ]; then
    echo "提示: 可通过 SKILL_DIRS 或在 Makefile.local 中配置 SKILL_SYNC_CMD 同步上述漂移副本。"
  fi
}

if [ "$CHECK_ONLY" -eq 0 ]; then
  sync_dirs
fi
check_drift
