# fysingbox 1.14.8-fysingbox-1.7.0 内核发布包

- **版本号**：`1.14.8-fysingbox-1.7.0`（基于上游 `SagerNet/sing-box v1.14.8`）
- **Git 提交**：`ed398c3`（分支 `fysingbox-1.7.0`）
- **编译环境**：`Go 1.27.2`，`CGO_ENABLED=0`，`-trimpath`
- **构建 Tags**：`with_quic,with_utls,with_acme,with_clash_api,badlinkname,tfogo_checklinkname0`

## 本版核心优化（v1.6.0 -> v1.7.0）

1. **上游内核升级至 `sing-box v1.14.8` + `sing-anytls v0.0.13`**
   - 修复 AnyTLS >64 KiB 帧截断缺陷与 `Session.Close()` 超时阻塞问题，提升大流量长连接稳定性。
2. **Linux 全链路 `TCP_NOTSENT_LOWAT = 131072`（128 KiB）**
   - 自动应用于 Linux 入站与出站 TCP 套接字，抑制慢链路发送队列膨胀（实测慢节点 Send-Q 压降约 95%），降低队头阻塞与高并发延迟抖动。
   - 可通过环境变量 `FYSB_TCP_NOTSENT_LOWAT` 调整（设为 `0` 可关闭）。
3. **SOCKS5 出站智能熔断与建连保护**
   - 默认建连超时 6 秒（`FYSB_SOCKS_CONNECT_TIMEOUT_SEC`）、完整握手超时 15 秒（`FYSB_SOCKS_HANDSHAKE_TIMEOUT_SEC`）。
   - 精准区分落地节点自身故障（鉴权失败/不可达）与目标站 ACL 拒绝（`request rejected, code=2`），不对正常节点误熔断；鉴权/不可达故障自动短时冷却并单探针自愈（`FYSB_SOCKS_AUTH_COOLDOWN_SEC` / `FYSB_SOCKS_FAIL_COOLDOWN_SEC`）。
4. **AnyTLS 活跃时间戳节流优化**
   - 降低高频读写路径原子更新开销，高速转发吞吐进一步提升。

## 文件清单与 SHA256 校验

- `fysingbox-linux-amd64`：`99a36a84a34b9e2d663f88e5825e5466f0de01cc620326cb36da130b7b5a03fb`
- `fysingbox-linux-arm64`：`3fa5365fa01250ca703d46df4b026fc1c847a84c7962f04aa3a7780a797a747e`
- `SHA256SUMS.txt`：Linux `sha256sum -c` 标准校验文件
- `upgrade-fysingbox.sh`：单机安全原子升级脚本（自动识别架构、升级前检查配置、失败自动回滚）

## Linux 快速校验与使用

```bash
tar -xzf fysingbox-1.14.8-fysingbox-1.7.0-linux.tar.gz
cd fysingbox-1.14.8-fysingbox-1.7.0-linux
sha256sum -c SHA256SUMS.txt
chmod +x fysingbox-linux-* upgrade-fysingbox.sh
./fysingbox-linux-amd64 version
```

- **单机原地升级**：`bash upgrade-fysingbox.sh`
- **sbadmin 面板同步**：将 `fysingbox-linux-amd64` 与 `fysingbox-linux-arm64` 放至 `/root/nsbsingbox/static/download/` 即可。
