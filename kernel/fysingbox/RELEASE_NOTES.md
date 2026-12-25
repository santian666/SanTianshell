# fysingbox 1.14.8-fysingbox-1.9.0 内核发布包

- **版本号**：`1.14.8-fysingbox-1.9.0`（基于上游 `SagerNet/sing-box v1.14.8`，复用与 `91.213.186.170` 线上全集群验活完全一致的二进制）
- **Git 基准**：`ed398c3`（分支 `fysingbox-1.7.0`）+ `v1.8.0` / `v1.9.0` 定制变更
- **编译环境**：`Go 1.27.2`，`CGO_ENABLED=0`，`-trimpath`，`-s -w`（已 strip 符号与 DWARF）
- **构建 Tags**：`with_gvisor,with_quic,with_dhcp,with_wireguard,with_utls,with_acme,with_clash_api,with_tailscale,with_ccm,with_ocm,with_cloudflared,with_usbip,with_openvpn,with_openconnect,badlinkname,tfogo_checklinkname0`

## 累计核心能力

### v1.9.0 新增
- **本地 Reality 握手与抗主动探测零回源**（`common/tls/fy_reality_local.go`）：本地校验 ClientHello Auth / SNI / ShortID 与分片防重放，合成伪装 TLS Flight，消除外网回源握手依赖与抖动。
- 支持通过环境变量 `FYSB_REALITY_LEGACY_FALLBACK=1` 回退旧回源模式，通过 `FYSB_REALITY_MAX_TIME_DIFF` 调整时间窗口。

### v1.8.0 新增
- **SIGHUP 精准无损热重载**（`box_reload.go` + Inbound / Outbound / Router / Connection / Reference 增量 Diff Reload）：
  - 未变更节点连接零中断；
  - AnyTLS 用户密码原位热更新，不重绑监听端口；
  - `atomic.Pointer` 无锁切换路由快照；
  - 仅精准断开受变更影响的 tag 连接（`CloseByTags`）。

### v1.7.0 基础能力
- 上游底座 `sing-box v1.14.8` + `sing-anytls v0.0.13`（修复 AnyTLS >64 KiB 帧截断与 `Session.Close()` 超时阻塞）。
- Linux 全链路 `TCP_NOTSENT_LOWAT = 131072`（128 KiB，可通过 `FYSB_TCP_NOTSENT_LOWAT` 调整，设为 `0` 关闭）。
- SOCKS5 出站智能熔断与建连保护（精确区分节点自身故障与目标站 ACL 拒绝）。
- `fyshield` 抗探测与握手整形、内存硬上限保护（`fy_memlimit`）、有界日志（`fy_capped_writer`）。

## 文件清单与 SHA-256 校验

- `fysingbox-linux-amd64`（79,315,068 字节）：`a24d36ec0cc3ad9dad542b951fb08c6597e364608b513e6453a82364aa947970`
- `fysingbox-linux-arm64`（73,793,660 字节）：`c8cf77a0a1295f143729d540f4c033cc057acf31f086f58e7473b78942b836a4`
- `SHA256SUMS.txt`：Linux `sha256sum -c` 标准校验文件
- `upgrade-fysingbox.sh`：兼容单实例 `sing-box.service` 与 sbadmin 多分片 `sing-box@*.service` 的原子升级脚本（自动识别架构、`flock` 加锁、预校验配置、`mv -fT` 原子替换、失败自动回滚）

## Linux 快速校验与使用

```bash
tar -xzf fysingbox-1.14.8-fysingbox-1.9.0-linux.tar.gz
cd fysingbox-1.14.8-fysingbox-1.9.0-linux
sha256sum -c SHA256SUMS.txt
chmod +x fysingbox-linux-* upgrade-fysingbox.sh
./fysingbox-linux-amd64 version
```

- **单机原地升级**：`bash upgrade-fysingbox.sh`
- **sbadmin 面板同步目录**：`/root/nsbsingbox/static/download/`（放入 `fysingbox-linux-amd64` 与 `fysingbox-linux-arm64`）
