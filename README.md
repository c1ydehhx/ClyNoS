# ClyNoS

Clyde Network Simulator，以 Go 實作的網路設備模擬器。目前提供 SSH CLI、running／startup configuration、介面設定與分頁檢視，以及 VLC 的 gRPC 介面狀態同步。

## VLC 介面狀態同步

Compose 現在包含 `vlc`、`switch`、`host` 三個服務。VLC 使用 `config/devices.json` 中的 `device_id` 與 gRPC 位址建立設備清單，將介面管理狀態保存在記憶體中；此清單目前不包含拓樸或封包連線資訊。

同步管道會並行運作：

- **Polling**：VLC 啟動時立即向每個設備呼叫 `DeviceStateService.GetInterfaces`，之後預設每 5 秒輪詢一次。各設備獨立輪詢，預設 RPC timeout 為 2 秒。
- **Event**：設備介面設定實際改變時，透過 `VLCService.ReportInterfaceEvent` 主動回報。CLI 不等待 VLC 回覆；短時間內的更新可合併，發送最新 revision。失敗時預設每秒重試最新狀態，polling 也會持續校正。

`device_id` 是部署設定，與可修改的 hostname 分開。Compose 固定使用 `sw1`、`host1`，因此更名或從 startup config 載入 hostname 都不會改變 ID。每次設備程式啟動都產生新的 UUID v4 `boot_id`；每個介面的 revision 從 1 開始，description 或 admin state 真正改變時加 1，重複相同指令不會增加。這些執行期識別資訊不寫入 startup config。

VLC 合併規則如下：

1. 新 boot 必須先由成功的 polling 確認，才接受該 boot 的事件；確認前的事件會重試。
2. 同一 boot 僅採用較大的數值 revision。舊 polling 不會覆蓋較新的事件；重複事件不重複套用。
3. 相同 revision 卻帶有不同 admin state 時拒絕更新。設備重啟並經 polling 確認後，接受新 boot 的 revision 1，拒絕舊 boot 的延遲事件與已退役 boot 的 snapshot。
4. 未登錄的設備、未知介面或無效訊息不會寫入記憶體。RPC 失敗時保留最後成功狀態並記錄錯誤，恢復連線後繼續同步。

目前同步的是 **admin state**：`no shutdown` 對應 `ADMIN_STATE_UP`，`shutdown` 對應 `ADMIN_STATE_DOWN`。這與實際 link 狀態分開，所以尚無 VLC 虛擬連線的 port 仍可能在 `show int brief` 顯示 `down`。

### 查詢與訊息格式

```sh
docker compose up --build -d
docker compose exec -T vlc vlcctl list
docker compose exec -T vlc vlcctl get sw1
# 直接向設備查詢，與 VLC 快取比較
docker compose exec -T vlc vlcctl -address switch:50051 snapshot
```

亦可從本機透過 `go run ./cmd/vlcctl -address localhost:50052 get sw1` 查詢。VLC 的 gRPC 連接埠只綁定本機 loopback；設備的 `50051` 留在 Compose 網路內。現階段 gRPC 使用實驗網路中的明文連線。

### VLC SSH 管理介面

VLC 也提供 SSH CLI，可直接登入：

```sh
ssh -p 2224 admin@localhost
```

預設帳號為 `admin`、密碼為 `1qaz@WSX`，與設備相同，可由 `CLYNOS_PASSWORD` 覆寫。登入後提示字元為 `vlc>`，可使用：

```text
vlc> show devices
<已成功同步的設備 ID、hostname、boot ID 與介面數量>
vlc> show device sw1
<該設備在 VLC 記憶體中的完整 JSON 快照>
vlc> show int brief
<所有已同步介面的 admin state 與 revision>
vlc> show version
<ClyNoS 標示、版本與 Virtual Link Controller 角色>
```

VLC 的管理指令讀取目前快取，支援 `help`／即時 `?`、唯一前綴縮寫、方向鍵、歷史指令、長輸出分頁及 `exit`／`quit` 登出。也可透過 `ssh -p 2224 admin@localhost 'show device sw1'` 取得完整、未分頁的 JSON。尚未同步到任何設備時，清單會顯示 `No synchronized devices.`。

VLC 使用獨立的 `vlc-data` volume 保存 SSH host key，重建容器後維持相同金鑰；刪除該 volume 後會重新產生。VLC 快取仍由 polling／event 建立，與此 SSH 金鑰的持久化分開。

Snapshot 的 JSON 表示例如：

```json
{
  "device_id": "sw1",
  "hostname": "SW1",
  "boot_id": "550e8400-e29b-41d4-a716-446655440000",
  "interfaces": [
    {"interface_id": "XGE01", "admin_state": "ADMIN_STATE_UP", "revision": "1"},
    {"interface_id": "XGE02", "admin_state": "ADMIN_STATE_DOWN", "revision": "3"}
  ]
}
```

Event 的 JSON 表示例如：

```json
{
  "device_id": "sw1",
  "boot_id": "550e8400-e29b-41d4-a716-446655440000",
  "interface": {
    "interface_id": "XGE01",
    "admin_state": "ADMIN_STATE_DOWN",
    "revision": "2"
  }
}
```

傳輸使用 gRPC／Protobuf，以上 JSON 是 `vlcctl` 的檢視格式。revision 在 Protobuf 中使用 `uint64`，依 [ProtoJSON 規則](https://protobuf.dev/programming-guides/json/) 輸出為十進位字串；VLC 以整數比較，避免字串排序與大數精度問題。RPC 定義與已產生的 Go 程式碼位於 `api/state/v1`，一般編譯不需要 protoc。修改 schema 後，安裝 protoc 並執行 `make generate` 可用固定版本的 Go plugins 重新產生程式碼。

`vlcctl event` 可從 stdin 接收上述 event JSON，呼叫相同的事件 RPC 進行診斷；回覆 `applied: false` 表示同 boot 的舊版或重複事件沒有改動快取。未知 boot 會回傳 `FailedPrecondition`。`get` 回傳的是 VLC 最後成功同步的快照；設備是否仍在線，可配合 `docker compose logs vlc` 查看輪詢錯誤。VLC 重啟後會重新輪詢建立快取。

### 部署參數

| 程式／參數 | 預設值 | 用途 |
| --- | --- | --- |
| clynos `-device-id` | 初始 `-hostname` 值 | 穩定設備識別，與執行中 hostname 分開 |
| clynos `-grpc-listen` | `:50051` | 介面 snapshot RPC |
| clynos `-vlc-address` | 空白 | 事件目標；空白時只提供 polling |
| clynos `-event-retry` | `1s` | 未成功回報狀態的重試間隔 |
| clynos `-rpc-timeout` | `2s` | 事件 RPC timeout |
| vlc `-listen` | `:50052` | 事件及查詢 RPC |
| vlc `-ssh-listen` | `:2224` | SSH 管理介面 |
| vlc `-user` | `admin` | SSH 帳號 |
| vlc `-host-key` | `data/vlc_ssh_host_ed25519_key` | SSH host key 路徑（Compose 使用 `/data/ssh_host_ed25519_key`） |
| vlc `-devices` | `config/devices.json` | 設備清單 |
| vlc `-poll-interval` | `5s` | 各設備的輪詢間隔 |
| vlc `-rpc-timeout` | `2s` | 設備 snapshot RPC timeout |

新增設備時，為每台設備指定唯一的 `-device-id`，並在 registry 加入相同 ID 與 Compose 服務位址。間隔及 timeout 必須為正值；重複 ID、無效地址或未知 JSON 欄位會在 VLC 啟動時被拒絕。修改 registry 後需重啟 VLC。

## 本機啟動

需要 Go 1.26（Go 的自動工具鏈下載亦可）。

```sh
go run ./cmd/clynos -hostname sw1 -type switch -ports 8
ssh -p 2222 admin@localhost
```

登入後：

```text
sw1> show int brief
Interface  Status  Speed   Description
XGE01      down    10 Gbps --
...
sw1> show version

 ▗▄▄▖▗▖ ▗▖  ▗▖▗▖  ▗▖ ▗▄▖  ▗▄▄▖
▐▌   ▐▌  ▝▚▞▘ ▐▛▚▖▐▌▐▌ ▐▌▐▌   
▐▌   ▐▌   ▐▌  ▐▌ ▝▜▌▐▌ ▐▌ ▝▀▚▖
▝▚▄▄▖▐▙▄▄▖▐▌  ▐▌  ▐▌▝▚▄▞▘▗▄▄▞▘

Version: 0.1.0
Hostname: sw1
Device: switch
Ports: 8
Platform: darwin/arm64
```

`Platform` 隨執行環境改變。版本標示直接定義在 `branding.go` 的 `VersionBanner` 常數中，不需要額外的標示檔案。修改此常數後重新編譯（容器使用 `docker compose up --build -d`）即可更新。

支援 `show interfaces brief`、`show interface brief`、`show running-config`（`show run`）、`help`、`?`、`exit`、`quit`。每個指令字詞可使用唯一前綴縮寫，例如 `show int bri`、`sh i b`、`sh ver`。不完整的指令會顯示 `Incomplete command`；有多個候選的縮寫會顯示 `Ambiguous command`。

互動模式按 `?` 不需 Enter 即可顯示說明，並保留目前輸入供繼續編輯；空白提示字元下的 `?` 與 `help` 顯示相同清單。也可輸入 `show ?`、`sh int ?` 或 `show int b?` 查看符合目前輸入的指令，完整指令後的 `?` 則顯示 `<cr>`。互動模式支援左右鍵移動游標、在游標位置插入文字、Backspace／Delete 刪除字元，以及 Home／End 移至指令首尾。上下鍵可瀏覽本次 session 最近 100 筆指令，向下回到最新位置時會恢復尚未送出的輸入及游標位置；歷史指令只在本次連線中保留。Ctrl-C 取消當前輸入，Ctrl-D 登出。亦可直接執行：

```sh
ssh -p 2222 admin@localhost 'show version'
```

未知指令會回傳錯誤；SSH exec 的退出碼為 1。SSH 僅提供 ClyNoS 指令，不提供作業系統 shell、SFTP 或轉發。

## 設定模式與 hostname

在一般模式輸入 `configure terminal`（可縮寫為 `conf t`）進入設定模式，再使用 `hostname <hostname>` 修改設備名稱。`hostname` 僅在設定模式提供；一般模式的 `help`／`?` 不列出它，直接輸入會回覆 `Unknown command`。

```text
sw1> conf t
Enter configuration commands. Use 'end' or 'exit' to return.
sw1(config)# hostname Core-SW1
Core-SW1(config)# show version
...
Hostname: Core-SW1
...
Core-SW1(config)# exit
Core-SW1> hostname OtherName
% Unknown command: hostname OtherName
Type 'help' for available commands.
Core-SW1>
```

設定模式中的 `exit`、`end` 或 Ctrl-Z 會返回一般模式；一般模式的 `exit` 會登出，`quit` 可在任一模式直接登出。`show` 指令在兩個模式都可使用。設定模式的 `?` 顯示該模式的指令，`hostname ?` 說明參數，且不會改變目前的名稱。

hostname 保留輸入的大小寫，沿用啟動參數的名稱驗證規則。變更立即套用於設備的執行中設定；其他 SSH 連線會在下一次顯示提示字元或執行 `show version` 時看到新名稱。各個 SSH session 的模式彼此獨立，新連線一律從一般模式開始。單次 SSH exec 也從一般模式開始，需要更名時請使用互動 shell。

running configuration 反映目前的記憶體設定。使用 `copy run start` 後，設備會在下次啟動時自動載入 startup configuration；未儲存的變更則不會在重啟後保留。若尚無 startup config，會使用 `-hostname` 與介面預設值。

## Running configuration 與介面設定

`show running-config` 可縮寫為 `show run` 或 `sh r`，在一般、全域設定及介面設定模式都能檢視目前的 hostname 與所有介面設定。介面依 port 編號排序；修改後的內容會立即反映於此輸出與其他 SSH 連線。

若只需要單一介面的設定，可在任何模式使用 `show running-config interface <interface>`，例如 `show run int XGE01` 或 `sh r i xge01`。輸出僅包含該介面區塊，介面名稱不分大小寫；查詢不會改變目前選取的介面。完整的 `show run` 仍顯示整台設備設定，`show run ?` 會同時列出 Enter 與介面查詢選項。

```text
sw1> show run int XGE01
interface XGE01
  no shutdown
sw1> conf t
Enter configuration commands. Use 'end' or 'exit' to return.
sw1(config)# int XGE01
sw1(config-if)# show this
interface XGE01
  no shutdown
sw1(config-if)# where
Current interface: XGE01
sw1(config-if)# int XGE07
sw1(config-if)# where
Current interface: XGE07
```

`show this` 與 `where` 只在介面設定模式提供，並使用本次 session 選取的介面；各 SSH session 的選取彼此獨立。在介面模式中，`show` 可縮寫為 `sho`，避免與 `shutdown` 的 `sh` 前綴產生歧義。

switch 的介面使用 `XGE01`、`XGE02` 等名稱，標稱速率為 10 Gbps；host 維持 `eth1`、`eth2` 等名稱及 1 Gbps。介面名稱不分大小寫，且只能選取設備既有的 port，不能透過指令建立額外介面。

```text
sw1> conf t
Enter configuration commands. Use 'end' or 'exit' to return.
sw1(config)# int XGE04
sw1(config-if)# description Interface 04 to ClyNoS-SW02
sw1(config-if)# no shutdown
sw1(config-if)# exit
sw1(config)# end
sw1> show run
hostname sw1

interface XGE01
  no shutdown

interface XGE02
  no shutdown

interface XGE03
  no shutdown

interface XGE04
  description Interface 04 to ClyNoS-SW02
  no shutdown
...
```

介面模式支援 `description <text>`、`no description`、`shutdown`、`no shutdown`，亦支援縮寫，例如 `desc`、`no shut`。description 保留大小寫及內部空格，上限為 256 個可列印 ASCII 字元。`hostname` 仍只在全域設定模式提供，description 與 shutdown 指令只在介面設定模式提供；各連線選取的介面互不影響。

介面模式可直接輸入 `int XGE07` 切換到另一個既有介面，新的 description／shutdown 操作會套用至新選取的介面。若輸入無效名稱，會顯示錯誤並維持原本的選取。介面模式的 `exit` 返回全域設定模式，再一次 `exit` 返回一般模式。`end` 或 Ctrl-Z 可直接返回一般模式；`quit` 在任何模式都能登出。

所有介面預設為 `no shutdown`。`shutdown` 在 `show int brief` 中顯示 `administratively down`；`no shutdown` 恢復為 `down`。VLC 尚未接入，因此管理啟用不代表實際 link 已連通。

## 儲存與檢視 startup configuration

`copy running-config startup-config`（可縮寫為 `copy run start`）會把當下完整的 running configuration 儲存成 `startup-config.cfg`。此指令在一般、全域設定與介面模式都可使用；再次執行會覆寫舊的 startup config。儲存採用暫存檔、檔案同步與原子替換，避免留下半份設定。

```text
sw1> copy run start
Copy complete: running-config -> startup-config.cfg
sw1> dir
Directory of flash:/

Size (bytes)  Name
...  startup-config.cfg
sw1> cat startup-config.cfg
hostname sw1

interface XGE01
  no shutdown
...
```

`dir` 顯示設定儲存區中此檔案的大小，尚未儲存時會顯示 `No files.`。`cat startup-config.cfg` 或 `show startup-config`（`show start`）讀取已存檔內容；後續的 running-config 變更不會改動此檔案，直到再次執行 `copy run start`。長輸出沿用內建分頁器。

本機預設儲存路徑是 `data/startup-config.cfg`，可使用 `-startup-config` 指定路徑。容器內使用 `/data/startup-config.cfg`，與 SSH host key 一同保存在各設備獨立的 named volume 中，重啟或重建容器後仍可載入。儲存檔權限為 `0600`。

設備啟動時，已儲存的 hostname 與介面設定會覆蓋啟動預設值。設備類型與 port 數量仍由啟動參數決定；若儲存檔包含不存在的介面、無效指令或無法讀取，程式會明確回報錯誤並停止啟動，避免只載入部分設定。刪除 named volume（例如 `docker compose down -v`）也會刪除其中的 startup config。

## 內建分頁器

互動 SSH 的指令輸出超過終端可顯示的行數時，會自動進入類似 less 的全畫面分頁器。可用以下按鍵操作：

| 按鍵 | 動作 |
| --- | --- |
| Space、f、Page Down | 下一頁；已在最後一頁時離開 |
| b、Page Up | 上一頁 |
| ↓、j、Enter | 下一行 |
| ↑、k | 上一行 |
| g、Home | 第一頁 |
| G、End | 最後一頁 |
| q、Ctrl-C | 離開檢視，回到原本的 CLI 模式 |

分頁器使用 SSH 提供的視窗寬高，縮放視窗後可在下一次操作時重新排版。離開時會還原終端畫面與游標。單次 SSH exec 或沒有 PTY 的連線會直接輸出完整文字，不啟用分頁，方便腳本及匯出設定：

```sh
ssh -p 2222 admin@localhost 'show run' > running.conf
```

## 設定

| 參數 | 預設值 | 用途 |
| --- | --- | --- |
| `-hostname` | `clynos` | 提示字元及設備名稱 |
| `-type` | `switch` | `host` 或 `switch` |
| `-ports` | `0`（自動） | host 預設 2、switch 預設 8；可指定 1–256 |
| `-listen` | `:2222` | SSH 位址 |
| `-user` | `admin` | SSH 登入帳號 |
| `-host-key` | `data/ssh_host_ed25519_key` | 自動產生並持久保存的 Ed25519 host key |
| `-startup-config` | `data/startup-config.cfg` | 啟動時載入及 `copy run start` 儲存的設定檔路徑 |

預設 SSH 帳號為 `admin`，密碼為 `1qaz@WSX`，可直接登入。若需自訂密碼，可設定非空的 `CLYNOS_PASSWORD` 環境變數；未設定或為空時使用預設密碼。每個設備使用獨立 host key。hostname 為 1–128 個英數字、點、底線 `_` 或連字號，首字需為英數字。例如 `FAB63_R3_X01-D4815-28-32-LTOR-NS` 可正常用於啟動參數與設定模式。

## Docker Compose

```sh
docker compose up --build -d
ssh -p 2222 admin@localhost   # sw1，8 ports
ssh -p 2223 admin@localhost   # host1，2 ports
```

Compose 將 SSH 綁定本機 loopback。容器使用非 root 帳號，host key 保存在各自的 named volume；可修改 Compose 以增加設備、port 數量與 SSH 對外連接埠。

```sh
docker compose down
```

## 驗證

```sh
go test -race -cover ./...
go vet ./...
```

單元測試涵蓋設備驗證、port 預設值、CLI 輸出、指令縮寫、問號說明、設定模式切換與隔離、hostname 底線及 128／129 字元邊界、running／startup config 差異、介面直接切換、單一介面查詢、show this／where 與模式隔離、設定儲存與開機載入、壞檔拒絕與原子寫入清理、並行儲存、跨連線存取、分頁器與終端還原、方向鍵編輯與歷史指令、長提示字元換行後的畫面與游標位置、並行更名存取、help 換行與提示字元位置、自訂版本標示、錯誤指令及輸入長度限制。整合測試啟動真實 TCP SSH server，驗證 host key 持久化、密碼拒絕與成功登入、exec、PTY 互動 shell、即時問號說明（未送出 Enter）、保留輸入後繼續執行縮寫指令、設定模式更名、方向鍵與歷史指令、長 hostname 與視窗寬度調整、跨 SSH 連線讀取新名稱、一般模式拒絕 hostname、未知指令退出碼及關閉連線。

## Docker 實測

需要 Docker daemon、Docker Compose 2.24.4 以上、Python 3 與 OpenSSH client，並確保本機 12222、12223、12224、15052 未被占用。以下使用獨立的測試 Compose project、測試連接埠與預設帳號密碼，可與一般實驗環境同時執行：

```sh
CLYNOS_PASSWORD=1qaz@WSX docker compose -f compose.yaml -f tests/compose.smoke.yaml -p clynos-validation up --build -d
python3 tests/docker_smoke.py
CLYNOS_PASSWORD=1qaz@WSX docker compose -f compose.yaml -f tests/compose.smoke.yaml -p clynos-validation down -v
```

測試會驗證兩台設備的 SSH exec、PTY shell、介面數量、自訂版本標示、help 提示字元位置、問號說明與指令縮寫、設定模式與 hostname 更名限制、底線與 128／129 字元邊界、游標編輯與歷史指令、跨連線名稱共用、錯誤密碼拒絕、未知指令退出碼、非 root UID 與私鑰權限，並透過實際重啟與強制重建測試容器，確認 startup config 與 host key 持久化、已儲存設定還原及未儲存設定捨棄。執行期間會短暫中斷此測試 project 的 SSH 連線。最後的清理指令只移除此測試 project 的容器、網路與 volumes。

VLC 測試另外涵蓋雙管道同步、僅使用 polling 的 host、事件去重與舊 revision、設備重啟後 boot／revision 重設、舊 boot 拒絕、設備離線恢復，以及 VLC 停機時設備 CLI 仍可操作並在重啟後恢復同步，以及 VLC SSH 的驗證、唯讀查詢、互動說明、分頁與 host key 持久化。Go 整合測試將下一次 poll 設為一小時後，再透過真實 SSH 下 shutdown，獨立證明 event 路徑可更新 VLC。

## 後續階段

目前介面狀態仍為模擬資料，未停用的介面顯示 `down`，停用的介面顯示 `administratively down`；速率為設備類型對應的標稱值。VLC 目前負責介面管理狀態同步；拓樸、TX/RX queues、封包 polling／stream 與 Docker 網路介面連接留待後續階段。後續可在設備模型之外加入 VLC transport，讓介面狀態與實際虛擬連線同步。
