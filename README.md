# ClyNoS

Clyde Network Simulator，以 Go 實作的網路設備模擬器。目前提供 SSH CLI、running／startup configuration、介面設定與分頁檢視，以及 VLC 的 gRPC 介面狀態同步與 virtual link 拓樸。

給第一次接觸架構的讀者：[Device 與 VLC 的 gRPC 同步圖解](doc/grpc-architecture.md)。

## VLC 介面狀態同步

主 Compose 包含 VLC、兩台 access switch（`sw1`、`sw2`）、一台 aggregation switch（`agg1`）與四台 host。VLC 使用 `config/devices.json` 中的 `device_id` 與 gRPC 位址建立設備清單，將介面管理狀態保存在記憶體中；拓樸另外由使用者撰寫 `config/link.json`，透過 VLC 的 `-links` 讀入。

同步管道會並行運作：

- **Polling**：VLC 啟動時立即向每個設備呼叫 `DeviceStateService.GetInterfaces`，之後預設每 5 秒輪詢一次。各設備獨立輪詢，預設 RPC timeout 為 2 秒。
- **Event**：設備介面設定實際改變時，透過 `VLCService.ReportInterfaceEvent` 主動回報。CLI 不等待 VLC 回覆；短時間內的更新可合併，發送最新 revision。失敗時預設每秒重試最新狀態，polling 也會持續校正。

`device_id` 是部署設定，與可修改的 hostname 分開。Compose 為各台設備指定固定 ID，因此更名或從 startup config 載入 hostname 都不會改變 ID。每次設備程式啟動都產生新的 UUID v4 `boot_id`；每個介面的 revision 從 1 開始，description 或 admin state 真正改變時加 1，重複相同指令不會增加。這些執行期識別資訊不寫入 startup config。

VLC 合併規則如下：

1. 新 boot 必須先由成功的 polling 確認，才接受該 boot 的事件；確認前的事件會重試。
2. 同一 boot 僅採用較大的數值 revision。舊 polling 不會覆蓋較新的事件；重複事件不重複套用。
3. 相同 revision 卻帶有不同 admin state 時拒絕更新。設備重啟並經 polling 確認後，接受新 boot 的 revision 1，拒絕舊 boot 的延遲事件與已退役 boot 的 snapshot。
4. 未登錄的設備、未知介面或無效訊息不會寫入記憶體。RPC 失敗時保留最後成功狀態並記錄錯誤，恢復連線後繼續同步。

設備回報 **admin state** 與 `speed_kbps`：`no shutdown` 對應 `ADMIN_STATE_UP`，`shutdown` 對應 `ADMIN_STATE_DOWN`。這與實際 link 狀態分開，所以尚無 VLC 虛擬連線的 port 仍可能在 `show int brief` 顯示 `down`。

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

VLC 預設將 SSH host key 存在容器內，重啟同一個容器會沿用金鑰，重建容器則重新產生。取消 `compose.yaml` 內 `vlc-data:/data` 與對應 volume 宣告的註解後，可保存金鑰供重建使用。VLC 快取仍由 polling／event 建立，與此 SSH 金鑰的儲存分開。

Snapshot 的 JSON 表示例如：

```json
{
  "device_id": "sw1",
  "hostname": "SW1",
  "boot_id": "550e8400-e29b-41d4-a716-446655440000",
  "interfaces": [
    {"interface_id": "XGE01", "admin_state": "ADMIN_STATE_UP", "revision": "1", "speed_kbps": "10000000"},
    {"interface_id": "XGE02", "admin_state": "ADMIN_STATE_DOWN", "revision": "3", "speed_kbps": "10000000"}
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
    "revision": "2",
    "speed_kbps": "10000000"
  }
}
```

傳輸使用 gRPC／Protobuf，以上 JSON 是 `vlcctl` 的檢視格式。revision 在 Protobuf 中使用 `uint64`，依 [ProtoJSON 規則](https://protobuf.dev/programming-guides/json/) 輸出為十進位字串；VLC 以整數比較，避免字串排序與大數精度問題。RPC 定義與已產生的 Go 程式碼位於 `api/state/v1` 與 `api/link/v1`，一般編譯不需要 protoc。修改 schema 後，安裝 protoc 並執行 `make generate` 可用固定版本的 Go plugins 重新產生程式碼。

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
| vlc `-links` | 空白（不建立連線） | 使用者提供的 topology JSON；Compose 使用 `config/link.json` |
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

running configuration 反映目前的記憶體設定。使用 `copy run start` 後，設備會在下次啟動時自動載入 startup configuration；未儲存的變更則不會在重啟後保留。首次啟動若尚無 startup config，會依 `-hostname` 與硬體規格建立並儲存預設設定。

## Hardware profile

switch 可在建立時定義多組速率與介面數量。Compose 使用 JSON 格式的 `CLYNOS_HARDWARE_PROFILE` 環境變數，例如 48 個 100 Gbps 加上 4 個 1 Gbps：

```yaml
services:
  switch:
    environment:
      CLYNOS_HARDWARE_PROFILE: >-
        {"port_groups":[{"speed_gbps":100,"count":48},{"speed_gbps":1,"count":4}]}
```

| 速率 | 介面前綴 |
| --- | --- |
| 1 Gbps | GE |
| 10 Gbps | XGE |
| 40 Gbps | FGE |
| 100 Gbps | HGE |
| 400 Gbps | FHGE |
| 800 Gbps | EHGE |

各速率獨立由 `01` 編號，因此上述規格產生 `HGE01`–`HGE48` 與 `GE01`–`GE04`。輸出依 `port_groups` 的順序排列，同速率若分成多組，編號會接續。每組數量必須為正整數，全部介面合計上限為 256；超過 99 時會使用 `100` 等編號。未知速率、欄位或無效 JSON 會停止啟動並回報錯誤。

亦可透過 CLI 指定相同 JSON，`-hardware-profile` 優先於環境變數：

```sh
go run ./cmd/clynos -hostname sw1 -hardware-profile '{"port_groups":[{"speed_gbps":100,"count":48},{"speed_gbps":10,"count":4}]}'
```

profile 僅適用於 switch，不能與非零的 `-ports` 同時使用。未設定 profile 時，switch 沿用 `-ports`（預設 8 個 10 Gbps）；host 維持 `eth1`、`eth2`（預設 2 個 1 Gbps）。主 `compose.yaml` 的兩台 access switch 各有 4 個 100 Gbps 加上 4 個 1 Gbps，共 8 個介面；agg switch 則有 4 個 100 Gbps 介面。

需要不同硬體規格時，直接修改 `compose.yaml` 的 `CLYNOS_HARDWARE_PROFILE`，例如上方的 48 個 100 Gbps 加上 4 個 1 Gbps；不需額外的部署 Compose 檔案。

首次啟動且容器的 `/data` 中沒有 `startup-config.cfg` 時，設備會建立 hostname 與全部介面的 `no shutdown` 設定，登入後立即可用 `dir`、`show start` 或 `cat startup-config.cfg` 查看。介面速率由 profile 決定，無須寫在 startup config 中；CLI 顯示與 VLC 同步均使用同一組介面。

已有的 startup config 會保留並載入。若修改 profile 後，舊設定含有已不存在的介面，啟動會失敗並指出該設定行，不會覆蓋舊檔。預設不使用資料 volume，重建容器會依新規格重新建立設定；若啟用了持久化，請為不同硬體規格使用獨立 project／volume，或先調整已儲存設定再切換規格。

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

switch 未指定 hardware profile 時，介面使用 `XGE01`、`XGE02` 等名稱，標稱速率為 10 Gbps；指定 profile 時依各速率前綴命名。host 維持 `eth1`、`eth2` 等名稱及 1 Gbps。介面名稱不分大小寫，且只能選取設備既有的 port，不能透過指令建立額外介面。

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

所有介面預設為 `no shutdown`。`shutdown` 在 `show int brief` 中顯示 `administratively down`；啟用的介面只有在 VLC 確認虛擬連線兩端都可用且速率相同時才顯示 `up`，未接線或條件不符時顯示 `down`。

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

`dir` 顯示設定儲存區中此檔案的大小。首次啟動即會建立預設 startup config；若執行中從外部移除檔案，才會顯示 `No files.`。`cat startup-config.cfg` 或 `show startup-config`（`show start`）讀取已存檔內容；後續的 running-config 變更不會改動此檔案，直到再次執行 `copy run start`。長輸出沿用內建分頁器。

本機預設儲存路徑是 `data/startup-config.cfg`，可使用 `-startup-config` 指定路徑。容器內使用 `/data/startup-config.cfg`，預設與 SSH host key 一同存在容器的檔案系統中。重啟同一個容器仍可載入，移除或重建容器後則重新建立預設設定。若需要重建後保留資料，可取消 `compose.yaml` 中 `/data` 掛載與對應 named volume 宣告的註解。儲存檔權限為 `0600`。

設備啟動時，已儲存的 hostname 與介面設定會覆蓋啟動預設值。設備類型、介面名稱、數量與速率仍由啟動參數／hardware profile 決定；若儲存檔包含不存在的介面、無效指令或無法讀取，程式會明確回報錯誤並停止啟動，避免只載入部分設定。啟用持久化時，刪除對應 named volume 也會刪除其中的 startup config，下次啟動會重新建立預設設定。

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
| `-hardware-profile` | `CLYNOS_HARDWARE_PROFILE`，未設定時為空 | switch 的 JSON port groups；各組指定 `speed_gbps` 與 `count` |
| `-listen` | `:2222` | SSH 位址 |
| `-user` | `admin` | SSH 登入帳號 |
| `-host-key` | `data/ssh_host_ed25519_key` | 自動產生並儲存的 Ed25519 host key |
| `-startup-config` | `data/startup-config.cfg` | 啟動時載入及 `copy run start` 儲存的設定檔路徑 |

預設 SSH 帳號為 `admin`，密碼為 `1qaz@WSX`，可直接登入。若需自訂密碼，可設定非空的 `CLYNOS_PASSWORD` 環境變數；未設定或為空時使用預設密碼。每個設備使用獨立 host key。hostname 為 1–128 個英數字、點、底線 `_` 或連字號，首字需為英數字。例如 `FAB63_R3_X01-D4815-28-32-LTOR-NS` 可正常用於啟動參數與設定模式。

## Docker Compose

```sh
docker compose up --build -d
ssh -p 2222 admin@localhost   # sw1，8 ports（HGE01–HGE04、GE01–GE04）
ssh -p 2223 admin@localhost   # host1，2 ports
ssh -p 2225 admin@localhost   # sw2
ssh -p 2226 admin@localhost   # agg1
ssh -p 2227 admin@localhost   # host2
ssh -p 2228 admin@localhost   # host3
ssh -p 2229 admin@localhost   # host4
```

Compose 將 SSH 綁定本機 loopback。容器使用非 root 帳號，預設不掛載資料 volume；startup config 與 SSH host key 只存在容器內。`docker compose restart` 會保留檔案，`docker compose down` 或重建容器則會移除檔案。VLC 的設備清單仍以唯讀方式掛載 `config/devices.json`。

```sh
docker compose down
```

一般部署統一維護 `compose.yaml`；設備數量、硬體規格與拓樸掛載都直接修改此檔，不另開部署用 override。

需要持久化時，取消 `compose.yaml` 內對應服務 `/data` 掛載與檔案底部同名 volume 宣告的註解。例如只保留 sw1 的設定：

```yaml
services:
  switch:
    volumes: ["switch-data:/data"]
volumes:
  switch-data:
```

啟用後仍使用相同指令：

```sh
docker compose up --build -d
docker compose down
```

此選項會沿用同一 project 原有的各服務資料 volumes；預設模式不會讀取或刪除這些 volumes。切換模式會重建容器，不會自動搬移容器內的檔案。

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

回歸測試明確啟用持久化，override 固定使用 8 個 10 Gbps switch 介面，與主 Compose 的混合速率規格分開。測試會驗證兩台設備的 SSH exec、PTY shell、介面數量、自訂版本標示、help 提示字元位置、問號說明與指令縮寫、設定模式與 hostname 更名限制、底線與 128／129 字元邊界、游標編輯與歷史指令、跨連線名稱共用、錯誤密碼拒絕、未知指令退出碼、非 root UID 與私鑰權限，並透過實際重啟與強制重建測試容器，確認 startup config 與 host key 持久化、已儲存設定還原及未儲存設定捨棄。執行期間會短暫中斷此測試 project 的 SSH 連線。最後的清理指令只移除此測試 project 的容器、網路與 volumes。

VLC 測試另外涵蓋雙管道同步、僅使用 polling 的 host、事件去重與舊 revision、設備重啟後 boot／revision 重設、舊 boot 拒絕、設備離線恢復，以及 VLC 停機時設備 CLI 仍可操作並在重啟後恢復同步，以及 VLC SSH 的驗證、唯讀查詢、互動說明、分頁與 host key 持久化。Go 整合測試將下一次 poll 設為一小時後，再透過真實 SSH 下 shutdown，獨立證明 event 路徑可更新 VLC。

Hardware profile 的 Docker 整合測試會自行啟動並清理持久化的 52 埠測試環境，使用 `tests/compose.smoke.yaml` 的 profile／port 參數，驗證預設 startup config、各速率顯示、跨速率介面設定、VLC 同步及重啟／重建後的設定還原。需要本機 3222、3223、3224、51052 未被占用，且測試 project 沒有既有資料：

```sh
python3 tests/hardware_smoke.py
```

Go 測試另涵蓋全部六種速率前綴、同速率分組編號、256 埠邊界、無效 profile、首次開機並行建立、既有設定保護，以及 52 埠設備透過真實 SSH／gRPC event 更新 VLC。

## 後續階段

Virtual link 提供實體鄰接關係與模擬 carrier 狀態。目前尚未轉送 Ethernet frame；MAC 學習、ARP、STP、TX/RX queues 與封包 polling／stream 留待後續階段。拓樸的每條 cable 只連兩個 endpoint，未來的 broadcast flooding 應由設備的 L2 層選擇輸出介面，再逐條 cable 傳送。


## Virtual link（第五個 PR）

使用者以 JSON 描述點對點的虛擬線路，VLC 啟動時讀入；修改檔案後需重啟 VLC。主 Compose 預設使用四台 host、兩台 access switch、一台 aggregation switch 的樹狀拓樸。下表列出 `config/link.json` 的完整連線：

| Endpoint A | Endpoint B | 速率 |
| --- | --- | --- |
| agg1/HGE01 | sw1/HGE01 | 100 Gbps |
| agg1/HGE02 | sw2/HGE01 | 100 Gbps |
| sw1/GE01 | host1/eth1 | 1 Gbps |
| sw1/GE02 | host2/eth1 | 1 Gbps |
| sw2/GE01 | host3/eth1 | 1 Gbps |
| sw2/GE02 | host4/eth1 | 1 Gbps |

每條線各占用一個介面，六條連線構成無迴圈的樹。JSON 的單條 cable 格式例如：

```json
{
  "links": [
    {"a": {"device_id": "sw1", "interface_id": "GE01"},
     "b": {"device_id": "host1", "interface_id": "eth1"}}
  ]
}
```

Device ID 需與 registry 完全相同；interface ID 不分大小寫。`{"links":[]}` 可表示沒有連線。檔案上限為 1 MiB，未知欄位、未知 device、重複使用同一介面、自接線及環狀拓樸會在啟動時被拒絕。Loop Prevention 採保守的 forest 規則，包含同一對設備之間的第二條線，也會視為 cycle 拒絕；目前沒有 STP 或 LAG。

實際介面名稱由設備 snapshot 確認。名稱不存在、設備未同步或離線、任一端 shutdown、速率為 0（舊版設備未提供）或速率不符時，link 保持 down，`show links` 會列出原因。Snapshot 與 event 的 `speed_kbps` 使用 uint64；例如 1 Gbps 為 `1000000`，100 Gbps 為 `100000000`，ProtoJSON 會以字串表示。同一 boot 內不允許更改速率。

```sh
ssh -p 2224 admin@localhost 'show links'
docker compose exec -T vlc vlcctl links
```

VLC 以獨立的 `DeviceLinkService.ApplyLinkStates` 回報整份 carrier 狀態，驗證設備 ID、boot ID 與各介面 revision，避免舊 RPC 把 shutdown 的介面打開。此狀態不寫入 startup config，也不增加 admin revision。VLC 停止時，設備會在 lease 到期後顯示 down；lease 為三倍 polling interval 加三倍 RPC timeout，最少 1 秒、最多 5 分鐘。設備 polling 失敗即視為 unavailable，成功 polling 後恢復；CLI 及設定操作不等待回報 RPC。

一般部署直接使用 `docker compose up --build -d` 啟動上述七設備拓樸。`tests/compose.links.yaml` 僅供自動測試使用，由測試腳本選擇三設備 fixture；一般部署不需載入它。

`python3 tests/link_smoke.py` 會自行建立、測試並清理獨立的 `clynos-link-validation` project，需要本機 3222、3223、3224、3225、51052 未被占用。涵蓋兩條 cable、速率 payload、SSH／RPC 查詢、shutdown 隔離、設備與 VLC 重啟、lease 到期、speed mismatch 與 cycle 拒絕。

### Review 分層

| 層 | 檔案／目錄 | 責任 |
| --- | --- | --- |
| 拓樸領域 | `internal/virtuallink` | JSON、實體鄰居、cycle 驗證、link 判定；不依賴 gRPC 或 L2 |
| VLC 協調 | `internal/vlc/links.go` | 整合 snapshot／availability、計算及非同步回報 carrier |
| 設備 runtime | `internal/device/virtual_link.go` | lease、boot／revision 驗證、介面 operational status |
| RPC adapter | `internal/telemetry/link.go`、`api/link/v1` | virtual link 的傳輸邊界與 generated code |

第五個 PR 僅處理 wiring 與 carrier；第六個 PR 的 MAC 邏輯位於獨立的 `internal/l2`，virtual link 不解析或分配 MAC。


## L2 Pre-construction（第六個 PR）

switch／host 本身與每個介面都有唯讀的 physical MAC address。`internal/l2` 提供 6-byte `Address` 值型別、解析、字串表示、unicast 判定及 `Broadcast()`，供之後的 Ethernet／ARP source 和 destination 欄位使用；目前尚未實作 ARP、MAC learning 或 frame forwarding。

MAC 使用 SHA-256 的版本化 domain，依穩定的 `device_id`、device／interface scope 與不分大小寫的介面名稱產生，並設為 locally administered unicast（U/L=1、I/G=0）。它不依賴 hostname、boot、介面排列或 volume，因此以相同 device ID／介面名稱重建容器時會維持相同 MAC。請為設備使用唯一的 device ID；這些是模擬位址，並非網卡廠商 OUI 分配的 globally unique MAC。

```sh
ssh -p 2222 admin@localhost 'show mac-address'
ssh -p 2223 admin@localhost 'show mac-address'
ssh -p 2224 admin@localhost 'show mac-address'
docker compose exec -T vlc vlcctl get sw1
```

設備的 `show mac-address` 在所有模式皆可使用（一般模式可縮寫為 `sh mac`，介面模式使用 `sho mac`），列出 device 與全部介面；VLC 列出目前 cache 中的所有設備與介面。MAC 不寫入可編輯的 running／startup config，也沒有修改 MAC 的 CLI。Snapshot 在 device 及 interface 層級帶有 `mac_address`，event 亦攜帶介面 MAC。同一 boot 內禁止改變 physical MAC；非 EUI-48、multicast、全零及設備內重複 MAC 都會被拒絕。舊版設備省略欄位時顯示 `unknown`。

| 層 | 檔案／目錄 | 責任 |
| --- | --- | --- |
| L2 領域 | `internal/l2` | Ethernet address、穩定 MAC 分配；不依賴 virtual link、gRPC 或 device |
| 設備硬體 | `internal/device/l2.go` | 初始化 device／NIC physical identity，設定載入時保留 |
| 查詢 | `internal/cli/l2.go` | 設備與 VLC 的唯讀 MAC 檢視 |
| 狀態邊界 | `internal/telemetry/device.go`、`api/state/v1`、`internal/vlc/store.go` | 回報及驗證唯讀 MAC metadata |

`python3 tests/link_smoke.py` 另外驗證三設備的 59 個不同 MAC、格式與旗標、SSH／RPC 查詢，以及更名、重啟及未掛載資料 volume 的容器重建後位址維持不變。Go 測試涵蓋固定 allocation 測試向量、32 台各 256 埠的位址、startup reload、profile 排列變更與無效／變動 MAC 的拒絕。
