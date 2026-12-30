# StarFileSync HTTP API

本文以 `internal/api/*.go` 的实际实现为准，覆盖 M1、M2 与前端重做新增的全部接口。

## 约定

- 基础路径 `/api`，请求与响应均为 JSON（`Content-Type: application/json`），UTF-8。
- 请求体上限 1 MiB；JSON 中出现未知字段按 400 处理；请求体后不得有多余内容。
- **认证**：单管理员，登录后服务端下发 `starfilesync_session` Cookie（HttpOnly、SameSite=Strict，默认有效期 7 天，登录时 `remember=true` 为 30 天）。除「认证」一节标注为公开的接口外，其余接口未登录一律返回 `401 {"error":"login required"}`。
- **本机令牌**（供桌面托盘等本机程序使用）：引擎启动时在 `<dataDir>/local-token` 生成 64 个 hex 字符（32 字节随机，权限 0600，已存在则沿用）。请求带 `Authorization: Bearer <token>`，且来源地址（`RemoteAddr`）为回环地址（127.0.0.0/8 或 ::1）、令牌常量时间比较一致时，视为已登录，无需 Cookie。令牌错误或来源非回环时按无会话处理（`401 login required`），不计入登录失败锁定。令牌不会出现在日志或任何 API 响应中。注意：Docker 端口映射下请求来源是网桥网关而非回环，所以令牌只在同一主机网络命名空间内（直接运行的进程）有效，容器外访问映射端口仍须用密码登录。同样地，同主机的反向代理会把外部请求变成回环来源，此时本机令牌是唯一屏障：不要把引擎放在同机反向代理之后并泄露令牌。
- **错误格式**：`{"error": "原因"}`。状态码约定：
  - `400` 参数错误 / 校验失败；
  - `401` 未登录；
  - `404` 资源不存在，未知的 `/api/*` 路径同样返回 404 JSON；
  - `409` 冲突（重复、被引用、无待确认操作等）；
  - `429` 登录失败过多；
  - `500` 未识别的内部错误。
- **「连通性失败不是 API 错误」**：`probe`、`test`、`browse`、`locate`、通知 `test` 遇到连接类失败时返回 `200`，在响应里用 `ok:false` / `error` 表达，前端据此显示错误但不阻断手动输入。
- **秘密**：端点的 `secrets` 与通知渠道的 `secret` 在响应中恒为 `"******"`（无值为 `""`）。请求里值为 `"******"` 表示保留原值；改变了连接位置（类型、路径、host、share、url、endpoint、bucket 等）却仍传 `"******"` → 400「更改了连接位置，请重新填写密码」。
- 时间字段为 RFC 3339。

---

## 认证（公开）

### GET /api/setup/status
→ `200 {"needsSetup": bool}`。尚未设置管理员密码时为 true。

### POST /api/setup
请求 `{"password": "…"}`（8–72 字节）。首次设置管理员密码并直接登录（下发 Cookie）。
→ `200 {"ok":true}`；已设置过 → `409`；密码长度不符 → `400`。

### POST /api/login
请求 `{"password": "…", "remember": false}`（`remember` 可选；true 时会话与 Cookie Max-Age 为 30 天，否则 7 天）。→ `200 {"ok":true}` 并下发 Cookie；密码错误或尚未 setup → `401`；连续失败 5 次后锁定 30 秒 → `429`。

### POST /api/logout
→ `204`。

### GET /api/info
需登录。→ `200 {"version","nodeName","dataDir","inDocker","goVersion"}`。`version` 由构建时 `-X main.version` 注入，未注入为 `dev`。

### GET /api/settings
需登录。→ `200 {"nodeName"}`。`settings` 表中的 `node_name` 优先于启动参数 `--node-name`。

### PUT /api/settings
需登录。请求 `{"nodeName": "…"}`（去首尾空白后 1–64 个字符，不能含 `@`、`:`、`/`）。→ `200 {"nodeName"}`；不合规 → `400`。立即生效于通知消息与之后新建/连接的备份库（已连接的不变），重启后保持。

### POST /api/settings/password
需登录。请求 `{"old": "…", "new": "…"}`（新密码 8–72 字节，同 setup）。→ `200 {"ok":true}`；原密码错误 `400 {"error":"原密码不正确"}`；新密码不合格 `400`；与登录共用失败锁定，连续失败过多 → `429`（带 `Retry-After`）。成功后除当前会话外的所有会话失效。

---

## 存储位置（端点）`endpoints`

端点对象：

```json
{"id":"uuid","name":"NAS","kind":"local|s3|webdav|smb|sftp","path":"/data","params":{"host":"…"},"secrets":{"pass":"******"}}
```

- `kind=local`：`path` 必须是绝对路径。
- `kind=s3`：`path` 以桶名开头（`bucket/prefix`）。
- `kind=webdav`、`smb`：具体参数（url、host、share、user 等）放在 `params`，密码等放在 `secrets`，连接时校验。
- `kind=sftp`：`path` 为服务器上的绝对路径；`params` 为 `host`、`port`（默认 22）、`user`、`key_file`（本节点上的私钥路径）、`host_keys`（已确认的主机密钥）；`secrets` 为 `pass`、`key_file_pass`。密码与私钥至少填一个。
  没有 `host_keys` 时一律拒绝连接。此时（或服务器密钥与已确认的不符时）测试接口返回 `ok=false` 并带 `hostKey:{"key","fingerprint","changed"}`，由用户核对指纹后把 `key` 填入 `params.host_keys` 再测试。

### GET /api/endpoints
→ `200 [endpoint…]`。

### POST /api/endpoints
请求 `{name, kind, path, params, secrets}`。→ `201 endpoint`；校验失败 → `400`。

### GET /api/endpoints/{id}
→ `200 endpoint`；不存在 → `404`。

### PUT /api/endpoints/{id}
请求同创建。→ `200 endpoint`。
- 位置字段变了而秘密仍为 `"******"` → `400`。
- 端点已被仓库或任务引用时，不能改类型或位置（路径、地址、主机）→ `409`；只能改名称、凭据等其它参数。

### DELETE /api/endpoints/{id}
→ `204`；仍被仓库/任务使用 → `409`；不存在 → `404`。

### POST /api/endpoints/{id}/probe
探测已保存端点的连通性。总是 `200 {"ok": bool, "error": "", "note"?: "…"}`。`note` 例如「目录尚不存在，首次使用时会自动创建」。

### POST /api/endpoints/test
测试**未保存**的配置。请求 `{id?, name, kind, path, params, secrets}`；带 `id` 时 `"******"` 的秘密沿用该端点已存的值（位置变了则 400）。响应同 probe：`200 {"ok", "error", "note"?}`。配置不合法 → `400`。

### POST /api/endpoints/browse
列存储位置下的子目录（只含目录），用于路径选择器。请求二选一：

```json
{"endpointId":"…","path":"子路径"}
{"endpoint":{"name":"","kind":"smb","path":"","params":{},"secrets":{}, "id":"可选"},"path":"子路径"}
```

- 同时提供或都不提供 → `400`。
- 已保存端点：`path` 相对该端点的 `path`；本机端点同理（响应里的 `path` 仍是相对子路径）。
- 草稿：以「无 path」打开（SMB 根=共享列表、S3 根=桶列表、WebDAV 根=url），`path` 相对后端根；草稿本机端点的 `path` 是绝对路径，为空时同 `GET /api/fs/local`。
- 响应为目录列表（见下「目录列表」）。目录不存在 → `200` + `notFound:true`；连接类失败 → `200` + `error`；超时 10 秒；最多 1000 项（超出 `truncated:true`）。
- 本机路径不是绝对路径 → `400`。

### GET /api/endpoints/{id}/files?path=&recursive=&limit=
列已保存存储位置下的**文件与目录**，用于核对镜像/备份在目标上留下了什么（local/smb/webdav/s3 通用）。

- `path`：相对该端点 `path` 的子路径，清理规则同 browse（`..` 不会逃出端点根）；默认空。
  若 `path` 指向端点根内一个指向外部的符号链接目录，会跟随该链接列出其内容；已登录用户本就能经 `/api/fs/local` 浏览本机，不额外限制。
- `recursive`：默认 `false`（只列直接子项）；非 `true/false` 等布尔值 → `400`。
- `limit`：默认 1000，上限 10000（超出按上限）；非正整数或非数字 → `400`。
- 端点不存在 → `404`。

```json
{"path":"sub","entries":[{"path":"rel/x.png","name":"x.png","size":123,"modTime":"2026-01-02T03:04:05Z","isDir":false}],
 "truncated":false,"totalFiles":1,"totalDirs":0,"totalBytes":123}
```

- `entries` 按 `path`（相对 `path` 参数）升序，目录项 `isDir:true`、`size:0`；`modTime` 未知时为 `null`（s3 取列举结果中的服务端修改时间，不逐个 HEAD）。最多返回 `limit` 项（保留字典序最小的），`truncated` 表示还有未返回的项。
- `totalFiles/totalDirs/totalBytes` 统计遍历到的**全部**内容，不受 `limit` 影响，可用于核对大目录的数量而不传输列表。遍历为流式，内存只与 `limit` 有关。
- 目录不存在 → `200` + `notFound:true`（合计为 0）；连接类失败或超过 120 秒 → `200` + `error`（带已统计的部分合计）。

---

## 本机目录 `fs`

### GET /api/fs/local?path=
列服务器**本机**目录的子目录（只含目录，跟随符号链接，按名称排序，最多 1000 项）。

- `path` 为空（Docker 下 `/` 等同于空）：
  - 非 Docker：`/` 的子目录。Windows 列盘符（`C:`、`D:`…，响应 `path` 为 `/`），`path=/` 与空相同；进入盘符用 `D:\`。
  - Docker（`STARFILESYNC_IN_DOCKER=1`）：读取 `/proc/self/mountinfo`，只列挂载点的第一层目录（如 `/src`、`/backup`、`/data`），排除 `/`、`/proc`、`/sys`、`/dev`、`/etc`、`/usr`、`/bin`、`/sbin`、`/lib*`、`/run`、`/var`；此时响应 `path` 为 `/`，`entries` 的名字不带前导 `/`。读取 mountinfo 失败时响应带 `error`。进入这些目录后不再限制。
- `path` 非空：必须是绝对路径，否则 `400`。
- 目录不存在 → `200` + `notFound:true`；读取失败（权限等）→ `200` + `error`。

### 目录列表（browse 与 fs/local 共用）

```json
{"path":"/data","entries":[{"name":"中文 目录","dir":true}],"truncated":true,"notFound":true,"error":"…"}
```

`entries` 恒为数组（可为空）；`truncated`、`notFound`、`error` 仅在有值时出现。

---

## 备份库 `repos`

仓库对象：

```json
{"id":"uuid","name":"r1","endpointId":"…","subPath":"kopia","maintainer":false,"createdAt":"…","retentionWarning":false,"lastVerify":{"at":"…","ok":true,"message":"…"},"busy":false}
```

`lastVerify` 是最近一次完整性校验（从未校验过为 null）；`busy` 表示正在维护或校验。由本节点维护的仓库每周自动校验一次，未通过时每天重试并发通知；
`POST /api/repos/{id}/verify` 立即校验（202；已在进行时 409）。校验会遍历全部版本并完整读取约 5% 的文件，期间同一仓库的备份排队等待。

`retentionWarning` 为 true 表示仓库全局保留策略不是永久保留（starfilesync 任务仍按任务设置保留）。

### GET /api/repos
→ `200 [repo…]`。该字段按仓库并行检查，不可达仓库最多等 3 秒并缓存失败结果 5 分钟。

### POST /api/repos
请求：

```json
{"name":"r1","endpointId":"…","subPath":"kopia","password":"…","mode":"create|connect"}
```

- `mode=create` 新建库，`connect` 连接已有库。
- `name`、`password` 必填，端点必须存在，否则 `400`。
- **同一位置（`endpointId` + 规范化 `subPath`，`a` 与 `/a/` 视为同一位置）已登记 → `409`「该位置已登记备份库」。**
- 位置与镜像任务的目标重叠 → `400`。
- 目标已有库（create）→ `409`；密码错误、端点不可达等 → `400`。
- 成功 → `201 repo`。

### GET /api/repos/locate?endpointId=&subPath=
向导判断备份库状态。→ `200 {"registered": "repoId"|null, "exists": bool, "error"?: "…"}`。

- `registered`：store 中该端点 + 规范化 `subPath` 已登记的库（重复数据取最早登记的一个）；已登记时 `exists:true` 且**不访问远端**。
- 未登记：检测该位置下是否存在 `kopia.repository.f`（超时 5 秒）。检测失败 → `200 {"registered":null,"exists":false,"error":"…"}`，前端视为「未知」。
- 端点不存在 → `404`。

### DELETE /api/repos/{id}
只断开连接（本机记录与配置），**绝不删除远端数据**。→ `204`；不存在 → `404`。

### GET /api/repos/{id}/recovery
下载恢复信息文本（`text/plain`，附件 `recovery.txt`）：端点类型、非敏感参数与官方 kopia CLI 连接命令；密码与凭据一律为占位符。

---

## 快照浏览与恢复

均需仓库存在（否则 `404`）。

### GET /api/repos/{id}/snapshots?source=&task=
→ `200 [{"id","source","startTime","endTime","files","bytes","partial"}…]`。`task` 为任务 ID 时按该任务的源筛选（优先于 `source`），任务不存在 → `400`。

### GET /api/repos/{id}/snapshots/{snap}/ls?path=&offset=&limit=
列快照内目录。`limit` 默认 200（有上限）。→ `200 {"entries":[{"name","dir","size","modTime","mode"}…],"total":N}`。路径非法 → `400`，不存在 → `404`。

### GET /api/repos/{id}/snapshots/{snap}/file?path=
下载单个文件（`application/octet-stream`，附件，支持 Range）。目录 → `400`。

### GET /api/repos/{id}/snapshots/{snap}/zip?path=
流式打包下载文件或目录（`application/zip`）。`path` 为空打包整个快照。

### POST /api/repos/{id}/snapshots/{snap}/restore
请求 `{"path":"快照内路径","destDir":"/绝对路径","overwrite":false}`。`destDir` 必须是绝对路径，否则 `400`。→ `200 {"ok":true,"files":N,"dirs":N,"bytes":N}`。

---

## 任务 `tasks`

任务对象：

```json
{
  "id":"uuid","name":"t1","mode":"backup|mirror",
  "sourceEndpointId":"","sourcePath":"/src",
  "targetRepoIds":["repoId"],
  "mirrorTargets":[{"endpointId":"…","subPath":""}],
  "mirror":{"deleteMinFiles":50,"deleteRatio":0.1,"trashDays":0},
  "watch":false,
  "schedule":{"kind":"manual|daily|weekly|interval|cron","at":"HH:MM","weekday":0,"hours":0,"cron":""},
  "excludes":[],
  "retention":{"keepLatest":0,"keepHourly":0,"keepDaily":0,"keepWeekly":0,"keepMonthly":0},
  "enabled":true
}
```

- `mode` 空按 `backup`。`sourceEndpointId` 为空表示本机源，`sourcePath` 必须是绝对路径；非空表示远端源，`sourcePath` 为端点内子路径，且不支持 `watch`。
- `sourcePaths`（仅 backup，可选）：多个本机目录或文件备份进同一份快照，此时 `sourcePath`、`sourceEndpointId` 必须为空，且不支持 `watch`。快照中按原路径分层（`D:\\Develop` → `D/Develop`），`excludes` 相对这个根书写（如 `/D/Develop/SDK`）。来源之间不能重复或互相包含。某个来源不存在时跳过它，运行记为 partial。
- backup：`targetRepoIds` 非空且不重复，`mirrorTargets` 必须为空；`retention` 为 null 表示不另设保留。
- mirror：`mirrorTargets` 非空，`targetRepoIds` 必须为空；`mirror` 缺省补默认值（`deleteMinFiles` 50、`deleteRatio` 0.1）；`deleteRatio` ∈ (0,1]（0 表示默认），`trashDays` ∈ 0..3650。
- `schedule` 校验失败 → `400`。

### GET /api/tasks
→ `200 [task…]`。

### POST /api/tasks
→ `201 task`。
- `400`：字段校验失败；镜像目标互相重叠，或与源、与任何仓库位置重叠。
- `409`：另一个备份任务与它同源并共享目标仓库；另一个镜像任务使用了重叠的目标。

### GET /api/tasks/{id}
→ `200 task`；不存在 → `404`。

### PUT /api/tasks/{id}
请求同创建，校验同创建（排除自身）。→ `200 task`。同时清除「已阻止」状态。

### DELETE /api/tasks/{id}
→ `204`。

### POST /api/tasks/{id}/run
手动触发一次运行，异步执行。→ `202 {"ok":true}`；不存在 → `404`。

### POST /api/tasks/{id}/confirm
确认镜像任务中被删除防护阻止的操作，并触发运行。→ `202 {"ok":true}`；当前没有待确认操作 → `409`。

### POST /api/tasks/{id}/cancel
停止任务当前的这一次运行，异步生效。→ `202 {"ok":true}`；任务不存在 → `404`；当前没有运行 → `409 {"error":"任务当前没有运行"}`。
被打断的目标记为 `canceled`（`message` 为「已取消」），其余目标不再开始；运行中合并的待运行触发一并丢弃，之后的定时、监听与手动触发照常生效。已传输的内容保留：备份下次运行会去重复用已上传的数据；镜像已复制到目标的文件留在目标中，下次运行继续。

### POST /api/tasks/run-all
对所有已启用（`enabled=true`）任务各触发一次运行，异步执行，不受全局暂停影响。→ `202 {"ok":true,"count":N}`，`N` 为被触发的任务数。

---

## 全局暂停 `pause`

### GET /api/pause
→ `200 {"paused":false}`。

### PUT /api/pause
请求 `{"paused":true}` → `200 {"paused":true}`；请求体无法解析或缺少 `paused` → `400`。状态保存在 settings 键 `paused`（`"1"`/`"0"`），重启后保持。

暂停期间定时触发、文件监听触发及监听退化后的定期扫描都不发起新运行（定时的下次运行时间照常顺延，恢复后不补跑）；手动 `POST /api/tasks/{id}/run`、`/confirm`、`/api/tasks/run-all` 不受影响，正在运行的任务不会被打断。

---

## 状态与运行记录

### GET /api/status
→ `200 [status…]`，每个任务一项：

```json
{"taskId":"…","running":false,"pending":false,"nextRun":"…"|null,
 "progress":{"hashedFiles":0,"hashedBytes":0,"uploadedBytes":0,"currentPath":""}|null,
 "lastStatus":"success","lastFinished":"…"|null,
 "blocked":false,"blockedMessage":"","watchDegraded":false,"lastMessage":"",
 "mirrorProgress":{"checkedFiles":0,"transferredFiles":0,"transferredBytes":0,"deletes":0}|null}
```

`lastStatus` 取值同下方运行记录 `status`，从未运行为 `""`。`lastMessage` 是最近一次已完成运行中的消息：优先取未成功目标（失败/部分/阻止）的 `message`，没有再取任一目标的首个非空 `message`，都没有则 `""`。`mirrorProgress` 仅镜像运行中非 null。

### GET /api/runs?task=&limit=&offset=
运行记录，按开始时间倒序。`limit` 默认 50、最大 500；`limit`、`offset` 非负整数，否则 `400`。每个任务最多保留最近 1000 条运行记录：每条记录结束时删除该任务更早的已结束记录（运行中的记录不删）。

```json
{"id":1,"taskId":"…","repoId":"…","targetKind":"repo|endpoint",
 "status":"running|success|partial|failed|canceled|blocked",
 "startedAt":"…","finishedAt":"…"|null,"files":0,"bytes":0,"errorCount":0,
 "message":"","failedPaths":[],"snapshotId":""}
```

`repoId` 是目标 ID：`targetKind=repo` 时为仓库 ID，`endpoint` 时为端点 ID。

`errorCount` 与 `failedPaths`（最多 200 条）：备份为 kopia 统计的出错条目；镜像失败时为最后一次 sync 尝试中 rclone 统计的错误数与出错路径（相对源/目标根），`message` 以首个逐文件错误开头（`镜像失败：N 个错误，例如 <路径>: <错误>`）。没有逐文件错误可记录时（如目标不可访问），`message` 为 `镜像失败：<rclone 的最终错误>`，镜像的 `errorCount` 为 1，`failedPaths` 为空。

---

## 通知渠道 `notify`

渠道对象：

```json
{"id":"uuid","name":"飞书","kind":"feishu|webhook","url":"https://…","secret":"******",
 "mode":"every|throttle|digest","throttleMinutes":0,"digestAt":"HH:MM",
 "notifyRecovery":false,"enabled":true}
```

校验：`name` 必填；`kind` 为 `feishu`/`webhook`；`url` 为绝对 http(s) 地址；`mode` 三选一；`throttleMinutes` ≥ 0；`mode=digest` 时 `digestAt` 必填且为 `HH:MM`。失败 → `400`。`secret` 传 `"******"` 保留原值。

### GET /api/notify/channels
→ `200 [channel…]`。

### POST /api/notify/channels
→ `201 channel`。

### GET /api/notify/channels/{id}
→ `200 channel`；不存在 → `404`。

### PUT /api/notify/channels/{id}
→ `200 channel`。

### DELETE /api/notify/channels/{id}
→ `204`。

### POST /api/notify/channels/{id}/test
同步发送一条测试消息。总是 `200 {"ok": bool, "error": ""}`；渠道不存在 → `404`。

Webhook 请求体（`run_finished` 事件）包含 `event`、`task{id,name,mode}`、`target{kind,…}`、`status`、`message`、`startedAt`、`finishedAt`、`files`、`bytes`、`errorCount`。
