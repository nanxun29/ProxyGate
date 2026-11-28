#!/bin/sh
# 容器入口：以 root 进入时修正 /data 属主，再降权到 proxygate(10001) 运行。
#
# 解决 bind mount 场景下 ./data 被 Docker 以 root 创建、容器内非 root 用户无法写入的问题
# （表现为：创建目录 /data/database 失败: permission denied，随后 CrashLoopBackOff）。
set -eu

DATA_DIR="${PROXYGATE_DATA_DIR:-/data}"

if [ "$(id -u)" = "0" ]; then
  mkdir -p "$DATA_DIR" 2>/dev/null || true

  # 只在属主不对时才递归 chown，避免每次启动都全量遍历
  if [ -d "$DATA_DIR" ]; then
    owner="$(stat -c '%u' "$DATA_DIR" 2>/dev/null || echo '')"
    if [ "$owner" != "10001" ]; then
      if ! chown -R 10001:10001 "$DATA_DIR" 2>/dev/null; then
        echo "警告: 无法修改 $DATA_DIR 的属主，请确认该目录可写（或手动执行 chown -R 10001:10001）。" >&2
      fi
    fi
  fi

  # 降权运行，同时保留可执行文件路径作为入口
  exec su-exec 10001:10001 /usr/local/bin/proxygate "$@"
fi

# 已通过 USER 指定的非 root 用户启动时，直接运行
exec /usr/local/bin/proxygate "$@"
