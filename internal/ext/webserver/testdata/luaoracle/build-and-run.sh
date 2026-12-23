#!/bin/sh
set -eu
exec 3>&1 1>&2
export DEBIAN_FRONTEND=noninteractive
apt-get update -qq
apt-get install -y -qq --no-install-recommends build-essential perl libpcre2-dev zlib1g-dev libssl-dev >/dev/null
cd /work
tar xzf or-1.29.2.5.tgz
cd openresty-1.29.2.5
rm -rf bundle/ngx_lua-0.10.31rc2
cp -r /work/ngx_lua bundle/ngx_lua-0.10.31rc2
./configure --prefix=/opt/or -j4 >/work/configure.log 2>&1 || { tail -50 /work/configure.log; exit 1; }
make -j4 >/work/make.log 2>&1 || { grep -n -i error /work/make.log | head -40; tail -40 /work/make.log; exit 1; }
make install >/dev/null 2>&1
/opt/or/nginx/sbin/nginx -V 2>&1 | head -3
grep -c ORACLE bundle/ngx_lua-0.10.31rc2/src/ngx_http_lua_directive.c
mkdir -p /work/pfx/logs /work/results
cd /work/corpus
n=0
for f in c*.conf; do
  b=${f%.conf}
  /opt/or/nginx/sbin/nginx -p /work/pfx -e stderr -c /work/corpus/$f -t >/work/results/$b.out 2>&1 && echo "EXIT 0" >>/work/results/$b.out || echo "EXIT $?" >>/work/results/$b.out
  n=$((n+1))
done
echo "ran $n configs"
cd /work
tar czf results.tgz results
echo "==BEGIN-RESULTS==" >&3
base64 -w0 results.tgz >&3
echo >&3
echo "==END-RESULTS==" >&3
