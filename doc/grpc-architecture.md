# Device 與 VLC 如何透過 gRPC 保持同步

這份文件給第一次接觸 ClyNoS 架構的讀者。讀完後，你應該能回答三件事：設備會告訴 VLC 什麼、VLC 如何判斷連線，以及為什麼訊息晚到也不會輕易蓋掉新設定。

本文以目前 `main` 的實作為準，使用一台 host 與一台 switch 作為簡化範例；正式環境可以有更多設備與介面。

> **先釐清兩個用語**：目前使用的是「一次請求、一次回覆」的 gRPC 呼叫，尚未使用長時間傳送多筆訊息的 gRPC stream。持續同步，是靠定期詢問與設定變更後再次呼叫來完成。下方 JSON 是方便閱讀的表示方式；網路上實際傳送的是 Protobuf 訊息，`vlcctl` 才將它轉成 JSON 顯示。

## 1. 先看全貌

![Device 與 VLC 的三種同步訊息：定期查詢、設備事件、連線結果回報](images/grpc-overview.drawio.png)

圖中的箭頭表示管理訊息。例如「把介面設為停用」或「這條線已經 down」，目前不承載 Ethernet 封包。

| 角色 | 它知道什麼 | 它負責什麼 |
| --- | --- | --- |
| Device：switch 或 host | 自己的介面設定、速率、目前是哪一次開機 | 接受 CLI 設定、回報自身狀態、顯示連線結果 |
| VLC | 拓樸，以及各設備最後成功同步的狀態 | 比較線路兩端的條件，判定 link up/down，再通知設備 |
| 使用者 | 希望建立的接線關係 | 編寫設備名單、拓樸與 Compose 設定 |

**設備掌握自己的設定；VLC 結合兩端資訊，判斷這條線能不能通。**

## 2. 「介面啟用」與「連線成立」是兩件事

文件中有兩種容易混淆的 state：

| 名稱 | 白話意思 | 由誰決定 |
| --- | --- | --- |
| Admin state | 使用者是否允許這個介面運作 | Device 上的 `shutdown`／`no shutdown` 設定 |
| Link state | 目前這條虛擬連線能不能成立 | VLC 綜合接線、設備是否可用、兩端 admin state 與速率判斷 |

例如 sw1 的 GE01 已經 `no shutdown`，但對端 host1 的 eth1 被 shutdown：sw1 的設定仍是啟用，連線結果則是 down。

在設備的 `show int brief` 中：

- `administratively down`：這個介面自己被 shutdown。
- `down`：介面可以運作，但目前沒有有效的 link up 結果，例如沒接線或對端不可用。
- `up`：VLC 確認連線成立，而且這份確認仍在有效時間內。

VLC 回報 link state 不會改寫設備的 shutdown 設定，也不會因此再產生一筆 admin 設定變更事件。

## 3. VLC 先從哪裡知道設備與接線？

VLC 啟動時讀取兩份檔案：

| 檔案 | 用途 | 範例 |
| --- | --- | --- |
| [`config/devices.json`](../config/devices.json) | 設備名單與 gRPC 位址 | `sw1` 的服務在 `switch:50051` |
| [`config/link.json`](../config/link.json) | 接線關係 | `sw1/GE01` 接到 `host1/eth1` |

一條 cable 的寫法如下：

```json
{
  "links": [
    {
      "a": {"device_id": "sw1", "interface_id": "GE01"},
      "b": {"device_id": "host1", "interface_id": "eth1"}
    }
  ]
}
```

接線檔只指定兩端，**不替設備指定速率**；速率要由設備回報。介面名稱也必須真的存在，例如 1 Gbps switch port 的前綴是 `GE`，10 Gbps 才是 `XGE`。

修改這兩份檔案後，需要重啟 VLC 才會重新讀取。程式會拒絕未知設備、重複使用介面及環狀拓樸；目前尚未實作 STP，同一對設備之間的第二條線也會視為迴圈而拒絕。

## 4. 三種同步訊息，分別解決什麼問題？

| 訊息 | 誰發起呼叫 → 誰接收 | 解決的問題 | 預設時機 |
| --- | --- | --- | --- |
| ① Polling：`GetInterfaces` | VLC → Device；Device 回覆完整狀態 | 建立基準、確認開機身分、補齊或校正狀態 | 啟動時立即詢問，之後每台設備每 5 秒一次 |
| ② Event：`ReportInterfaceEvent` | Device → VLC | 介面設定變更後，盡快告知 VLC | 有變更便通知；傳送失敗後預設每 1 秒重試最新狀態 |
| ③ Link state：`ApplyLinkStates` | VLC → Device | 讓設備顯示 VLC 判斷出的連線結果 | 狀態更新後重算，並定期回報以延長有效時間 |

Polling 像定期點名，Event 像有事立即報告，Link state 則是 VLC 整理資訊後給設備的判定結果。三者各司其職，不需要等使用者下查詢指令才同步。

### ① Polling：取得設備完整狀態

VLC 呼叫 `DeviceStateService.GetInterfaces`，請求內容是空訊息 `{}`。設備回覆自己的身分與**全部介面**：

```json
{
  "device_id": "host1",
  "hostname": "host1",
  "boot_id": "11111111-1111-4111-8111-111111111111",
  "interfaces": [
    {
      "interface_id": "eth1",
      "admin_state": "ADMIN_STATE_UP",
      "revision": "1",
      "speed_kbps": "1000000"
    },
    {
      "interface_id": "eth2",
      "admin_state": "ADMIN_STATE_UP",
      "revision": "1",
      "speed_kbps": "1000000"
    }
  ]
}
```

| 欄位 | 可以怎麼理解 |
| --- | --- |
| `device_id` | 設備的固定識別碼；修改 hostname 不會改變它 |
| `hostname` | 顯示給使用者看的名稱 |
| `boot_id` | 這次開機的識別碼；每次設備程式重啟都換一個 |
| `interface_id` | 設備上的介面名稱 |
| `admin_state` | 介面是否啟用；`UP` 表示允許運作，並非保證線路已 up |
| `revision` | 該介面設定的版號；設定實際變更才增加，重啟後從 1 開始 |
| `speed_kbps` | 設備宣告的速率；1 Gbps 是 1,000,000 kbps |

範例中 eth2 雖然是 `ADMIN_STATE_UP`，但若沒有接線，CLI 仍會顯示 down。

JSON 裡的 `revision`、`speed_kbps` 用字串表示，是 Protobuf 大整數的 JSON 表示規則；程式比較版號時仍用數字，不用字串排序。

### ② Event：回報一個介面的變更

使用者在 host1 的 eth1 執行 `shutdown` 後，該介面的 revision 從 1 變成 2。Device 呼叫 `VLCService.ReportInterfaceEvent`：

```json
{
  "device_id": "host1",
  "boot_id": "11111111-1111-4111-8111-111111111111",
  "interface": {
    "interface_id": "eth1",
    "admin_state": "ADMIN_STATE_DOWN",
    "revision": "2",
    "speed_kbps": "1000000"
  }
}
```

這筆訊息只描述一個介面。若多個介面改變，會各自回報；如果短時間連續修改或 VLC 暫時不可用，可以合併中間通知，之後補送最新狀態。

VLC 回覆 `{"applied": true}`，表示這筆事件更新了快取。`{"applied": false}` 通常表示這是舊版或重複事件，快取沒有改變；它不是「這條線 down」的意思。

Event 是加速同步的管道。完整的介面名單、hostname，以及新一次開機的身分，仍由 Polling 確認。

### ③ Link state：把判定結果回報給設備

VLC 得知 host1 的 eth1 被 shutdown 後，判定與它相接的 sw1/GE01 也應該顯示 down，於是呼叫 sw1 的 `DeviceLinkService.ApplyLinkStates`：

```json
{
  "device_id": "sw1",
  "boot_id": "22222222-2222-4222-8222-222222222222",
  "lease_ms": "21000",
  "ports": [
    {
      "interface_id": "GE01",
      "revision": "1",
      "up": false
    }
  ]
}
```

**為了讓範例完整且容易閱讀，這裡假設 sw1 只有 GE01 一個介面。實際回報必須列出收件設備的全部介面，包括沒有接線的介面；不能只送這次變動的 port。**

這份訊息有幾個重點：

- `device_id`、`boot_id` 都屬於**收件設備 sw1**，不是剛送 Event 的 host1。
- GE01 的 `revision` 使用 sw1 自己目前的版號，所以仍可為 1；host1/eth1 的版號 2 不會被拿來套在 sw1 上。
- `up` 是連線判定結果；沒有接線的介面也會收到 `false`。
- `lease_ms` 是這份結果可以使用多久，單位為毫秒；`21000` 代表 21 秒。

設備會先檢查自己的身分、開機識別碼、介面名單與各介面 revision；如果任何一項不符，或 VLC 要打開一個已被 shutdown 的介面，就拒絕整份更新。只有全部通過，才一起替換 link 狀態與有效期限，成功回覆 `{}`。

## 5. 一次 shutdown，兩端如何達成同步？

![host1 shutdown 後，VLC 收到事件、重新判斷連線，再平行回報 host1 與 sw1](images/shutdown-sync.drawio.png)

1. 使用者在 host1/eth1 執行 `shutdown`，本地設定立即生效，revision 增加。
2. Device 回報 Event；若事件尚未成功送達，Polling 也能取得這個新狀態。
3. VLC 更新快取，結合拓樸重新判斷這條連線為 down。
4. VLC 平行向兩端設備回報各自的完整 link 狀態。
5. 兩端分別驗證、套用。host1/eth1 顯示 `administratively down`；sw1/GE01 仍是 `no shutdown`，但顯示 `down`。

這是非同步更新，兩端不保證在同一瞬間改變畫面。CLI 不需要等待 VLC 才接受設定，正常情況下系統會逐步收斂到一致的結果。

## 6. 訊息晚到、重複或重啟，怎麼避免更新錯誤？

把 `boot_id` 想成「第幾次開機」，把 `revision` 想成「這次開機內，第幾版介面設定」。兩者一起看，才能知道訊息是否適用。

| 情況 | 系統如何處理 |
| --- | --- |
| 先收到 revision 3，才收到 revision 2 | 保留 3，不讓晚到的舊資料倒蓋 |
| 同一筆事件重送 | 相同版號、相同狀態不會重複套用 |
| 相同版號卻宣告不同 admin state | 拒絕，避免兩個互相矛盾的結果 |
| 設備重啟，revision 又從 1 開始 | 先由成功 Polling 確認新的 `boot_id`，再接受這次開機的事件 |
| 收到上一輪開機的事件或 link 回報 | 拒絕，避免操作到錯誤的開機實例 |
| VLC 根據舊 revision 算完，設備卻已修改設定 | 設備拒絕這份 link 回報，等待 VLC 下一輪依最新狀態重算 |

同一輪開機內，介面的名單與速率也必須保持一致。改變硬體規格需重啟設備，之後再由 Polling 確認。

當本地 shutdown 設定改變時，設備還會清除該介面先前的 link up 確認。這樣 `no shutdown` 不會立即沿用停用前的舊結果，而是等待 VLC 再確認一次。

## 7. 其中一方暫時不見，會怎樣？

| 狀況 | 你會看到的行為 |
| --- | --- |
| Event 傳送失敗 | Device 保留待送狀態並重試；Polling 仍持續校正 |
| Device 無法被成功 Polling | VLC 保留最後成功資料供查詢，但將設備視為 unavailable，相關連線判為 down |
| Device 再次可被 Polling | 確認目前開機身分與設定，再重新計算連線；單靠 Event 不會把已判定不可用的設備改回在線 |
| VLC 停止 | Device 仍能接受 CLI；若一直沒收到新的有效確認，lease 到期後顯示 down |
| VLC 重啟 | 從設定檔重建拓樸，重新 Polling 建立記憶體快取，再回報 link 狀態 |

預設 Polling 是 5 秒、RPC timeout 是 2 秒，link 結果的 lease 為 **21 秒**。也就是設備從最後一次成功套用起，最多先沿用這份確認 21 秒。VLC 會定期續期；若更改 Polling／timeout 參數，lease 也會跟著調整。

這個機制避免 VLC 已停止，設備卻永遠記著舊的 up。快取和 lease 都是執行中的資料，不會寫入 startup-config。

## 8. 怎麼知道 VLC 為什麼判定 down？

在 VLC 使用 `show links`，或執行 `vlcctl links`，可以看到整條 cable 的兩端與原因：

| `reason` | 意思 |
| --- | --- |
| `up` | 兩端可用、介面啟用、速率一致 |
| `device unavailable` | 至少一端設備尚未確認可用，或已失聯 |
| `unknown interface` | 接線檔填了設備上不存在的介面 |
| `administratively down` | 至少一端被 shutdown |
| `speed unknown` | 至少一端未提供非零速率 |
| `speed mismatch` | 兩端速率不同 |

`VirtualLinkService.ListLinks` 的 JSON 回覆例如：

```json
{
  "links": [
    {
      "a": {"device_id": "sw1", "interface_id": "GE01"},
      "b": {"device_id": "host1", "interface_id": "eth1"},
      "up": false,
      "reason": "administratively down",
      "speed_kbps": "0"
    }
  ]
}
```

這是查詢結果，與回報給設備的 `ApplyLinkStates` 不同：查詢結果會列出 cable 兩端與判定原因；送往設備的訊息則帶有收件設備身分、revision 與 lease。目前只有 link up 時才填入兩端相同的速率，down 時此欄為 0。

## 9. 想親眼看同步，可以從這裡開始

```sh
# VLC 掌握的設備資料：最後成功同步的快取
docker compose exec -T vlc vlcctl get host1

# 直接向 host1 查詢目前狀態，不經過 VLC 快取
docker compose exec -T vlc vlcctl -address host:50051 snapshot

# VLC 判斷的線路狀態與原因
docker compose exec -T vlc vlcctl links

# Device 顯示的實際模擬介面狀態
ssh -p 2223 admin@localhost 'show int brief'

# VLC 中的同步與線路狀態變更紀錄
docker compose logs --tail 50 vlc
```

設備狀態 JSON 裡的 `ADMIN_STATE_UP`，與 `show int brief` 的 link `up` 並不是同一個欄位；比較資料時，要先分清楚正在看「設定」還是「連線結果」。

## 附錄：不必先讀程式，也能查的 RPC 對照

同一個程序可以提供多個 gRPC service，這裡沒有因為多一個 service 就另外啟動一個容器。

| RPC 完整名稱 | 接收方／Compose 網路內 port | 回覆內容 |
| --- | --- | --- |
| `DeviceStateService.GetInterfaces` | Device：50051 | 該設備的完整 snapshot |
| `VLCService.ReportInterfaceEvent` | VLC：50052 | 是否有更新快取的 `applied` |
| `DeviceLinkService.ApplyLinkStates` | Device：50051 | 成功為空訊息 `{}`；失敗則回覆錯誤 |
| `VirtualLinkService.ListLinks` | VLC：50052 | 全部 cable 的判定結果 |
| `VLCService.GetDevice`／`ListDevices` | VLC：50052 | VLC 目前的設備快取 |

以上四種主要訊息的結構，定義在 [`state.proto`](../api/state/v1/state.proto) 與 [`link.proto`](../api/link/v1/link.proto)。想對照實作時，可從 [`telemetry/device.go`](../internal/telemetry/device.go)、[`vlc/links.go`](../internal/vlc/links.go) 與 [`device/virtual_link.go`](../internal/device/virtual_link.go) 開始。
