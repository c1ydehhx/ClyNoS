# ClyNoS

Clyde Network Simulator，以 Go 實作的網路設備模擬器。目前完成 `plan.md` 的第一階段：設備 CLI 與 SSH 管理入口。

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
eth1       down    1 Gbps  --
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

支援 `show interfaces brief`、`show interface brief`、`help`、`?`、`exit`、`quit`。每個指令字詞可使用唯一前綴縮寫，例如 `show int bri`、`sh i b`、`sh ver`。不完整的指令會顯示 `Incomplete command`；有多個候選的縮寫會顯示 `Ambiguous command`。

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

目前尚未實作儲存設定；重新啟動程式或容器後，hostname 會回到 `-hostname` 的啟動值。

## 設定

| 參數 | 預設值 | 用途 |
| --- | --- | --- |
| `-hostname` | `clynos` | 提示字元及設備名稱 |
| `-type` | `switch` | `host` 或 `switch` |
| `-ports` | `0`（自動） | host 預設 2、switch 預設 8；可指定 1–256 |
| `-listen` | `:2222` | SSH 位址 |
| `-user` | `admin` | SSH 登入帳號 |
| `-host-key` | `data/ssh_host_ed25519_key` | 自動產生並持久保存的 Ed25519 host key |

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

單元測試涵蓋設備驗證、port 預設值、CLI 輸出、指令縮寫、問號說明、設定模式切換與隔離、hostname 底線及 128／129 字元邊界、方向鍵編輯與歷史指令、長提示字元換行後的畫面與游標位置、並行更名存取、help 換行與提示字元位置、自訂版本標示、錯誤指令及輸入長度限制。整合測試啟動真實 TCP SSH server，驗證 host key 持久化、密碼拒絕與成功登入、exec、PTY 互動 shell、即時問號說明（未送出 Enter）、保留輸入後繼續執行縮寫指令、設定模式更名、方向鍵與歷史指令、長 hostname 與視窗寬度調整、跨 SSH 連線讀取新名稱、一般模式拒絕 hostname、未知指令退出碼及關閉連線。

## Docker 實測

需要 Docker daemon、Docker Compose 2.24.4 以上、Python 3 與 OpenSSH client，並確保本機 12222、12223 未被占用。以下使用獨立的測試 Compose project、測試連接埠與預設帳號密碼，可與一般實驗環境同時執行：

```sh
CLYNOS_PASSWORD=1qaz@WSX docker compose -f compose.yaml -f tests/compose.smoke.yaml -p clynos-validation up --build -d
python3 tests/docker_smoke.py
CLYNOS_PASSWORD=1qaz@WSX docker compose -f compose.yaml -f tests/compose.smoke.yaml -p clynos-validation down -v
```

測試會驗證兩台設備的 SSH exec、PTY shell、介面數量、自訂版本標示、help 提示字元位置、問號說明與指令縮寫、設定模式與 hostname 更名限制、底線與 128／129 字元邊界、游標編輯與歷史指令、跨連線名稱共用、錯誤密碼拒絕、未知指令退出碼、非 root UID 與私鑰權限，並強制重建測試容器確認 host key 持久化。執行期間會短暫中斷此測試 project 的 SSH 連線。最後的清理指令只移除此測試 project 的容器、網路與 volumes。

## 後續階段

目前介面為模擬資料，狀態皆為 `down`，`1 Gbps` 為預設標稱速率，description 為 `--`。尚未實作 VLC、拓樸設定、TX/RX queues、封包 polling 或 stream，也尚未連接 Docker 網路介面。後續可在設備模型之外加入 VLC transport，讓介面狀態與實際虛擬連線同步。
