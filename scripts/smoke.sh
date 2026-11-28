#!/usr/bin/env bash
# ProxyGate 本地验收脚本
#
# 用途：在开发机（不需公网）验证核心链路：
#   认证 → 基础域名 → 代理创建/转发 → 禁用生效 → 唯一性 → 安全校验
#   → 手动证书导入 → HTTPS 复用泛域名证书 → 未知域名 404 → 仪表盘/日志
#
# 使用前先启动服务（示例）：
#   PROXYGATE_DATA_DIR=./data-dev \
#   PROXYGATE_HTTP_ADDR=0.0.0.0:8081 \
#   PROXYGATE_HTTPS_ADDR=0.0.0.0:8443 \
#   PROXYGATE_ADMIN_ADDR=127.0.0.1:18080 ./proxygate
#
#   ./scripts/smoke.sh
set -uo pipefail

ADMIN_BASE="${ADMIN_BASE:-http://127.0.0.1:18080/api/v1}"
HTTP_PORT="${HTTP_PORT:-8081}"
HTTPS_PORT="${HTTPS_PORT:-8443}"
DOMAIN="${DOMAIN:-a.test.local}"
UPSTREAM_PORT="${UPSTREAM_PORT:-9999}"
ADMIN_USER="${ADMIN_USER:-admin}"
ADMIN_PASS="${ADMIN_PASS:-Passw0rd!2026}"

WORKDIR="$(cd "$(dirname "$0")/.." && pwd)"
TMP="$WORKDIR/tmp-smoke"
CJ="$TMP/cookies.txt"
UPSTREAM_PID=""
PASS=0
FAIL=0

CURL=(curl -s --noproxy '*' -m 10)
HDR_JSON=(-H "Content-Type: application/json" -H "X-Requested-With: ProxyGate")

cleanup() {
  [ -n "$UPSTREAM_PID" ] && kill "$UPSTREAM_PID" 2>/dev/null
}
trap cleanup EXIT

ok()   { PASS=$((PASS+1)); printf '  \033[32mPASS\033[0m %s\n' "$1"; }
bad()  { FAIL=$((FAIL+1)); printf '  \033[31mFAIL\033[0m %s\n' "$1"; [ -n "${2:-}" ] && printf '       %s\n' "$2"; }
head1() { printf '\n\033[1m%s\033[0m\n' "$1"; }

# api METHOD PATH [JSON] -> 输出响应体，返回 HTTP 状态码到 $STATUS
api() {
  local method="$1" path="$2" body="${3:-}"
  local args=(-b "$CJ" -c "$CJ" -X "$method" "$ADMIN_BASE$path" -o "$TMP/resp.json" -w '%{http_code}')
  if [ -n "$body" ]; then
    printf '%s' "$body" > "$TMP/req.json"
    args+=("${HDR_JSON[@]}" --data-binary "@$TMP/req.json")
  elif [ "$method" != "GET" ]; then
    args+=(-H "X-Requested-With: ProxyGate")
  fi
  STATUS=$("${CURL[@]}" "${args[@]}")
  cat "$TMP/resp.json"
}

json_get() { python -c "import json,sys;d=json.load(open(sys.argv[1]));print(eval(sys.argv[2]))" "$TMP/resp.json" "$1" 2>/dev/null; }

expect_status() {
  local want="$1" name="$2"
  if [ "$STATUS" = "$want" ]; then ok "$name (HTTP $STATUS)"; else bad "$name" "期望 HTTP $want，实际 $STATUS：$(head -c 200 "$TMP/resp.json")"; fi
}

rm -rf "$TMP"; mkdir -p "$TMP"

head1 "0. 前置检查"
if ! "${CURL[@]}" "$ADMIN_BASE/auth/status" -o "$TMP/status.json" -w '%{http_code}' | grep -q 200; then
  echo "无法访问管理接口 $ADMIN_BASE，请先启动服务"; exit 1
fi
ok "管理接口可访问"
INIT=$(python -c "import json;print(json.load(open('$TMP/status.json'))['data']['initialized'])" 2>/dev/null)
if [ "$INIT" = "True" ]; then
  echo "该实例已初始化，脚本需要全新数据目录"; exit 1
fi
ok "实例未初始化（全新数据目录）"

head1 "1. 管理员初始化与会话"
api POST /auth/setup "{\"username\":\"$ADMIN_USER\",\"password\":\"$ADMIN_PASS\"}" > /dev/null
expect_status 201 "初始化管理员"
api PUT /auth/password '{"oldPassword":"wrong","newPassword":"AnotherPass123"}' > /dev/null
expect_status 400 "拒绝错误的当前密码"
api GET /auth/me > /dev/null
expect_status 200 "会话有效（/auth/me）"

head1 "2. 基础域名"
api POST /domains "{\"domain\":\"$DOMAIN\",\"remark\":\"验收测试\",\"enabled\":true,\"defaultTlsStrategy\":\"auto\"}" > /dev/null
expect_status 201 "新增基础域名"
BASE_ID=$(json_get "d['data']['id']")
api POST /domains "{\"domain\":\"$DOMAIN\",\"enabled\":true}" > /dev/null
expect_status 409 "重复基础域名被拒绝"
api POST "/domains/$BASE_ID/check" > /dev/null
echo "       DNS 检测结果：$(json_get "d['data']['dnsStatus']") $(json_get "d['data']['dnsDetail']" | head -c 120)"

head1 "3. 测试上游与 HTTP 代理"
mkdir -p "$TMP/upstream" && echo "hello-from-upstream" > "$TMP/upstream/index.html"
( cd "$TMP/upstream" && exec python -m http.server "$UPSTREAM_PORT" --bind 127.0.0.1 >/dev/null 2>&1 ) &
UPSTREAM_PID=$!
sleep 1

api POST /proxies "{\"name\":\"blog\",\"baseDomainId\":$BASE_ID,\"subdomainMode\":\"auto\",\"targetScheme\":\"http\",\"targetHost\":\"127.0.0.1\",\"targetPort\":$UPSTREAM_PORT,\"tlsMode\":\"off\",\"enabled\":true}" > /dev/null
expect_status 201 "创建 HTTP 代理（自动生成子域名）"
PROXY_ID=$(json_get "d['data']['id']")
FULL=$(json_get "d['data']['fullDomain']")
[ "$FULL" = "blog.$DOMAIN" ] && ok "子域名按应用名称生成：$FULL" || bad "子域名生成不符合预期" "$FULL"

BODY=$("${CURL[@]}" -H "Host: $FULL" "http://127.0.0.1:$HTTP_PORT/")
[ "$BODY" = "hello-from-upstream" ] && ok "反向代理转发成功" || bad "反向代理转发失败" "$BODY"

CODE=$("${CURL[@]}" -o /dev/null -w '%{http_code}' -H "Host: unknown.$DOMAIN" "http://127.0.0.1:$HTTP_PORT/")
[ "$CODE" = "404" ] && ok "未知 HTTP 域名返回 404" || bad "未知 HTTP 域名未返回 404" "实际 $CODE"

head1 "4. 启用/禁用即时生效"
api POST "/proxies/$PROXY_ID/disable" > /dev/null
expect_status 200 "禁用代理"
CODE=$("${CURL[@]}" -o /dev/null -w '%{http_code}' -H "Host: $FULL" "http://127.0.0.1:$HTTP_PORT/")
[ "$CODE" = "404" ] && ok "禁用后不再转发（404）" || bad "禁用后仍在转发" "实际 $CODE"
api POST "/proxies/$PROXY_ID/enable" > /dev/null
CODE=$("${CURL[@]}" -o /dev/null -w '%{http_code}' -H "Host: $FULL" "http://127.0.0.1:$HTTP_PORT/")
[ "$CODE" = "200" ] && ok "启用后恢复访问（200）" || bad "启用后仍不可访问" "实际 $CODE"

head1 "5. 唯一性与安全校验"
api POST /proxies "{\"name\":\"blog\",\"baseDomainId\":$BASE_ID,\"subdomainMode\":\"manual\",\"subdomain\":\"blog\",\"targetScheme\":\"http\",\"targetHost\":\"127.0.0.1\",\"targetPort\":$UPSTREAM_PORT,\"tlsMode\":\"off\",\"enabled\":true}" > /dev/null
expect_status 409 "重复完整域名被拒绝"
api POST /proxies "{\"name\":\"meta\",\"baseDomainId\":$BASE_ID,\"subdomainMode\":\"random\",\"targetScheme\":\"http\",\"targetHost\":\"169.254.169.254\",\"targetPort\":80,\"tlsMode\":\"off\",\"enabled\":true}" > /dev/null
expect_status 403 "云元数据地址被拒绝"
api POST /proxies "{\"name\":\"loop\",\"baseDomainId\":$BASE_ID,\"subdomainMode\":\"random\",\"targetScheme\":\"http\",\"targetHost\":\"127.0.0.1\",\"targetPort\":$HTTP_PORT,\"tlsMode\":\"off\",\"enabled\":true}" > /dev/null
expect_status 400 "指向代理入口的循环配置被拒绝"
api POST /proxies "{\"name\":\"reserved\",\"baseDomainId\":$BASE_ID,\"subdomainMode\":\"manual\",\"subdomain\":\"admin\",\"targetScheme\":\"http\",\"targetHost\":\"127.0.0.1\",\"targetPort\":$UPSTREAM_PORT,\"tlsMode\":\"off\",\"enabled\":true}" > /dev/null
expect_status 409 "保留子域名被拒绝"

head1 "6. 手动证书与 HTTPS"
if [ ! -f "$TMP/wc.crt" ]; then
  openssl req -x509 -newkey rsa:2048 -nodes -keyout "$TMP/wc.key" -out "$TMP/wc.crt" -days 365 \
    -subj "/CN=*.$DOMAIN" -addext "subjectAltName=DNS:*.$DOMAIN" >/dev/null 2>&1
fi
python - "$TMP" "$DOMAIN" <<'PY'
import json,sys,os
tmp,domain=sys.argv[1],sys.argv[2]
crt=open(os.path.join(tmp,'wc.crt')).read(); key=open(os.path.join(tmp,'wc.key')).read()
open(os.path.join(tmp,'import.json'),'w').write(json.dumps({"name":"验收泛域名证书","certPem":crt,"keyPem":key}))
PY
api POST /certificates/import "$(cat "$TMP/import.json")" > /dev/null
expect_status 201 "导入手动泛域名证书"
CERT_ID=$(json_get "d['data']['id']")
AUTORENEW=$(json_get "d['data']['autoRenew']")
[ "$AUTORENEW" = "False" ] && ok "手动证书默认不自动续期" || bad "手动证书 autoRenew 应为 false" "$AUTORENEW"

api POST /proxies "{\"name\":\"app\",\"baseDomainId\":$BASE_ID,\"subdomainMode\":\"manual\",\"subdomain\":\"app\",\"targetScheme\":\"http\",\"targetHost\":\"127.0.0.1\",\"targetPort\":$UPSTREAM_PORT,\"tlsMode\":\"manual\",\"certificateId\":$CERT_ID,\"enabled\":true}" > /dev/null
expect_status 201 "创建使用手动证书的 HTTPS 代理"

CODE=$("${CURL[@]}" -o /dev/null -w '%{http_code}' -H "Host: app.$DOMAIN" "http://127.0.0.1:$HTTP_PORT/")
[ "$CODE" = "308" ] && ok "HTTP 自动跳转 HTTPS（308）" || bad "未按预期跳转" "实际 $CODE"

BODY=$("${CURL[@]}" --resolve "app.$DOMAIN:$HTTPS_PORT:127.0.0.1" -k "https://app.$DOMAIN:$HTTPS_PORT/")
[ "$BODY" = "hello-from-upstream" ] && ok "HTTPS 反向代理成功" || bad "HTTPS 反向代理失败" "$BODY"

SAN=$(echo | openssl s_client -connect "127.0.0.1:$HTTPS_PORT" -servername "app.$DOMAIN" 2>/dev/null | openssl x509 -noout -ext subjectAltName 2>/dev/null | tr -d ' ')
echo "$SAN" | grep -q "DNS:\*.$DOMAIN" && ok "实际下发的是泛域名证书（多子域可共用）" || bad "证书未按预期加载" "$SAN"

CODE=$("${CURL[@]}" --resolve "nope.$DOMAIN:$HTTPS_PORT:127.0.0.1" -k -o /dev/null -w '%{http_code}' "https://nope.$DOMAIN:$HTTPS_PORT/")
[ "$CODE" = "404" ] && ok "被证书覆盖但未注册的 HTTPS 域名返回 404" || bad "未注册 HTTPS 域名行为异常" "实际 $CODE"

head1 "7. 仪表盘、状态与日志"
api GET /dashboard > /dev/null
expect_status 200 "仪表盘数据"
PROXIES=$(json_get "d['data']['stats']['proxies']")
HTTPS_N=$(json_get "d['data']['stats']['httpsEnabled']")
[ "$PROXIES" = "2" ] && ok "统计代理数量正确（2）" || bad "统计代理数量不符" "$PROXIES"
[ "$HTTPS_N" = "1" ] && ok "统计 HTTPS 启用数量正确（1）" || bad "HTTPS 统计不符" "$HTTPS_N"

api GET /system/status > /dev/null
expect_status 200 "系统状态"
RUNNING=$(json_get "d['data']['engine']['running']")
[ "$RUNNING" = "True" ] && ok "内置代理引擎运行中" || bad "引擎状态异常" "$RUNNING"

api GET "/logs?page=1&pageSize=5" > /dev/null
TOTAL=$(json_get "d['data']['total']")
[ "$TOTAL" -gt 0 ] && ok "操作日志已记录（$TOTAL 条）" || bad "操作日志为空"

head1 "8. 凭据泄露检查"
LEAK=$("${CURL[@]}" -b "$CJ" "$ADMIN_BASE/certificates?page=1&pageSize=50" | grep -c "PRIVATE KEY" || true)
[ "$LEAK" = "0" ] && ok "证书接口未返回私钥" || bad "证书接口泄露了私钥"
LEAK=$("${CURL[@]}" -b "$CJ" "$ADMIN_BASE/dns-providers" | grep -c "secretKey" || true)
[ "$LEAK" = "0" ] && ok "DNS Provider 接口未返回密钥" || bad "DNS Provider 接口泄露了密钥"

printf '\n\033[1m结果：%d 通过，%d 失败\033[0m\n' "$PASS" "$FAIL"
[ "$FAIL" -eq 0 ]
