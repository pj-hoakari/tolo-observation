# Observation 入出力仕様

package: `tolo.observation.v1`
実現するコンテキスト: observation_context.md（ドメイン定義 observation_domain.md）
役割: 計測値の収集・永続化と、誘導サービス（Flow／Line）のオーケストレータ
手動介入（現場誘導のシステム接点）と運用状態の変更（ゲート開閉・観測点設定変更）も本サービスが直接受け、次回の最適化・誘導要求に反映する

対象外: WebRTC のシグナリング（別デプロイ単位の Edge Bridge Service が担う）と、映像の中継・映像越しの設定変更（ページ間で完結しマイクロサービスを介さない）
エッジ端末（観測ページ端末とカメラ端末）のライフサイクル管理（登録・登録解除。Heartbeat は観測ページ端末のみ）は本仕様に含む

## RPC 一覧

### 計測値の受け入れ（エッジ端末・Guest Service から）

| RPC | 説明（ユビキタス言語） | 呼び出し元 | 認可 | 関連ドメインイベント |
|---|---|---|---|---|
| ReportMeasurements | 観測点からの計測値（人数カウント）を受け取り、正準単位（人/分）へ正規化して永続化する。QR（設置箇所×種類ごとの発行 URL）由来の人数計上も計測源のひとつ | 観測ページ端末（ブラウザ、Connect）、Guest Service | `event_access` + events.report／サービス間（token_use=service） | MeasurementReceived／GuestCountedViaQr |

### エッジ端末・観測点の管理（WebRTC 除く）

| RPC | 説明（ユビキタス言語） | 呼び出し元 | 認可 | 関連ドメインイベント |
|---|---|---|---|---|
| RegisterEdgeDevice | エッジ端末を登録する。観測点は登録しない。観測ページ端末は観測点0個で登録し、観測点は AddObservationPoint で追加する。カメラ端末は観測ページ端末1つを紐づけ先として指定する | 管理 UI（オーナー／スタッフ） | `event_access` + events.manage | EdgeDeviceRegistered／CameraLinked |
| UnregisterEdgeDevice | エッジ端末を登録解除する。撤去した端末を運用から外す操作。観測ページ端末の配下観測点は観測不能化する。カメラ端末の登録解除では、BFF が先に IdP のデバイス認可失効を記録してから登録解除を確定する | 管理 UI（オーナー／スタッフ） | `event_access` + events.manage | EdgeDeviceUnregistered／ObservationPointDisabled（観測ページ端末のみ）／CameraUnlinked |
| ReportCameraTransport | カメラ端末の映像方式を記録する。管理 UI が初期設定のときに Web Serial で読み取ったファームウェアの申告を送る（ADR-0136） | 管理 UI（オーナー／スタッフ） | `event_access` + events.manage | CameraTransportReported |
| ListEdgeDevices | イベント配下のエッジ端末と観測点、種別、映像方式、カメラの紐づけを返す（管理 UI とスタッフアプリの表示用。グラフ紐づけは Graph Authoring の GetGraph 側） | 管理 UI（オーナー／スタッフ）、スタッフアプリ | `event_access` + events.read | （参照のみ） |
| ListEdgeDeviceObservationPoints | 指定した観測ページ端末の観測点をすべて返す。観測ページが、検知ラインの計上先として選ぶ観測点と、表示する観測点を得るために使う（ADR-0105、ADR-0137） | エッジ端末（観測ページ端末） | `event_access` + events.report | （参照のみ） |
| AddObservationPoint | 指定した観測ページ端末に、カメラ方式の観測点を1つ追加する。設置する人が観測ページから観測点を作る操作（ADR-0137） | エッジ端末（観測ページ端末） | `event_access` + events.report | ObservationPointRegistered |
| Heartbeat | 観測ページ端末の稼働（WebRTC で待ち受けていること）を通知する。途絶が30秒を超えると、切断と観測不能化に波及する。カメラ端末は呼べない | エッジ端末（観測ページ端末） | `event_access` + events.report | EdgeDeviceStarted／EdgeDeviceDisconnected／ObservationPointDisabled／ObservationPointReEnabled |
| UpdateObservationPointConfig | スタッフ操作による観測点設定変更を反映する（誘導への介入と同じく本サービスが直接受ける） | スタッフアプリ | `event_access` + events.operate | ObservationPointReconfigured |

### 手動介入・運用状態の変更（現場誘導のシステム接点。誘導ドメイン所属）

| RPC | 説明（ユビキタス言語） | 呼び出し元 | 認可 | 関連ドメインイベント |
|---|---|---|---|---|
| OperateGate | ゲート（窓口）を開設・閉鎖する。開閉とサービスレート設定値は次回の局所行列誘導の入力になる（誘導への介入として本サービスが直接受ける） | スタッフアプリ | `event_access` + events.operate | GateOpened／GateClosed（局所行列誘導所属） |
| ToggleDangerFlag | 危険フラグ（手動危険宣言）を立てる・下げる。即時トリガーとして次回最適化要求に同梱。ルートで立てた時点の流量は、ルートの容量ヒントにも使う（ADR-0172、ADR-0178） | スタッフアプリ、管理 UI | `event_access` + events.operate | DangerFlagToggledByOperator（Flow 側 DangerFlagRaised/Lowered の契機） |
| RegisterScheduleEvent | スケジュール（開演等の予定）を登録する。スケジュールトリガーの発生源 | スタッフアプリ | `event_access` + events.operate | ScheduleEventRegistered |
| ReportCongestion | 混雑を手動報告する | スタッフアプリ | `event_access` + events.operate | CongestionManuallyReported |
| CorrectQueue | 行列状態を手動補正する（局所行列誘導へ渡す） | スタッフアプリ | `event_access` + events.operate | QueueManuallyCorrected |
| SetRouteDirection | スタッフが採ったルートの向き（両通行、from→to の一方通行、to→from の一方通行）を保存する。保存した向きは次回の最適化要求でルートの現在の向きとして Flow へ渡す（ADR-0170） | スタッフアプリ、管理 UI | `event_access` + events.operate | RouteDirectionSetByOperator |
| SetRouteRestriction | スタッフがルートを閉じたこと、開け直したことを保存する。閉じたルートは次回の最適化要求で無効のエッジとして Flow へ渡す（ADR-0173） | スタッフアプリ、管理 UI | `event_access` + events.operate | RouteRestrictionSetByOperator |

### 状況の参照

| RPC | 説明（ユビキタス言語） | 呼び出し元 | 認可 | 関連ドメインイベント |
|---|---|---|---|---|
| GetGuestSnapshot | その時点のゲスト向け状況を集約して返す。通常経路は Guest Service への push であり、本 RPC は push 欠落時の復旧・突き合わせ用 | Guest Service（復旧時のみ） | サービス間（token_use=service） | （復旧用参照） |
| GetEventOverview | スタッフ向けの詳細状況（スナップショット・提案・危険フラグ・行列状態・流れの判定とその理由・ルートの向きと容量ヒントと閉鎖）を返す | スタッフアプリ、管理 UI | `event_access` + events.read | （参照のみ） |

### 観測設定値

| RPC | 説明（ユビキタス言語） | 呼び出し元 | 認可 | 関連ドメインイベント |
|---|---|---|---|---|
| GetObservationSettings | イベントの観測設定値（履歴期間、イベント種別、通行制限の提案を使うか）を返す | 管理 UI | `event_access` + events.read | （参照のみ） |
| UpdateObservationSettings | イベントの観測設定値（履歴期間、イベント種別、通行制限の提案を使うか）を変更する | 管理 UI | `event_access` + events.manage | ObservationSettingsChanged／EventTypeAssigned |

### 呼び出す側（本サービスがクライアントになる RPC）

| 相手 | RPC | 目的 | 関連ドメインイベント（本コンテキスト側） |
|---|---|---|---|
| Graph Authoring | GetCurrentRevision／GetObservationPointMappings／GetGatePoints | グラフ・紐づけ・設計時ゲート指定の取得。紐づけは GetCurrentRevision で得た `revision_id` を指定して読み、グラフと同じ版にそろえる | — |
| Flow Control | Optimize | 観測スナップショット確定等を契機に最適化要求（検知状態・手動介入を同梱） | OptimizationRequested／OptimizationResultPersisted |
| Line Control | GuideQueues | 行列把握・案内・形状最適化の要求 | 同上 |
| Operation | RequestProposalDelivery | 提案の配信依頼（配送の振り分けはスタッフ間コミュニケーションが担う）。Flow／Line の応答を Operation の型へ変換して渡す。イベントの所属テナントを `tenant_id` に入れる | — |
| Guest Service | （PubSub: `guest-status` へ publish） | スナップショット確定・行列状態更新のたびにゲスト向け状況（混雑・行列。`GuestStatus`。ID と数値のみ）を publish。誘導提案・表示名は含めない（提案はスタッフ向け、表示名の付与は Guest Service） | （ゲスト側 GuestViewUpdated の源） |
| Operation | RecordFeedbackValues | Flow が出力したフィードバック値の引き渡し（テナント内蓄積用）。Operation の型へ変換して渡す。イベントの所属テナントを `tenant_id` に入れる | — |
| Reference Aggregation | GetReferenceValues | コールドスタート用参照値の取得（短期イベント等）。Flow の型へ変換して `OptimizeRequest.references` に同梱する | — |
| Graph Authoring | GetQrLocations | QR 設置箇所の取得（QR 方式の観測点として扱う）。GetCurrentRevision で得た `revision_id` を指定する。QR 由来計上の受け付けではリクエストの `tenant_id`、観測サイクルではイベントの所属テナントを `tenant_id` に入れる | — |

## 参考 proto 定義

```proto
syntax = "proto3";
package tolo.observation.v1;
import "google/protobuf/timestamp.proto";
import "tolo/kernel/v1/kernel.proto";

service MeasurementIngestService {
  rpc ReportMeasurements(ReportMeasurementsRequest) returns (ReportMeasurementsResponse);
}

service EdgeDeviceService {
  rpc RegisterEdgeDevice(RegisterEdgeDeviceRequest) returns (RegisterEdgeDeviceResponse);
  rpc UnregisterEdgeDevice(UnregisterEdgeDeviceRequest) returns (EdgeDevice);
  rpc ReportCameraTransport(ReportCameraTransportRequest) returns (EdgeDevice);
  rpc ListEdgeDevices(ListEdgeDevicesRequest) returns (ListEdgeDevicesResponse);
  rpc ListEdgeDeviceObservationPoints(ListEdgeDeviceObservationPointsRequest) returns (ListEdgeDeviceObservationPointsResponse);
  rpc AddObservationPoint(AddObservationPointRequest) returns (AddObservationPointResponse);
  rpc Heartbeat(HeartbeatRequest) returns (HeartbeatResponse);
  rpc UpdateObservationPointConfig(UpdateObservationPointConfigRequest) returns (ObservationPoint);
}

service ManualInterventionService {
  rpc OperateGate(OperateGateRequest) returns (OperateGateResponse);
  rpc ToggleDangerFlag(ToggleDangerFlagRequest) returns (ToggleDangerFlagResponse);
  rpc RegisterScheduleEvent(RegisterScheduleEventRequest) returns (RegisterScheduleEventResponse);
  rpc ReportCongestion(ReportCongestionRequest) returns (ReportCongestionResponse);
  rpc CorrectQueue(CorrectQueueRequest) returns (CorrectQueueResponse);
  rpc SetRouteDirection(SetRouteDirectionRequest) returns (SetRouteDirectionResponse);
  rpc SetRouteRestriction(SetRouteRestrictionRequest) returns (SetRouteRestrictionResponse);
}

service StatusQueryService {
  // ゲスト向け状況（guest-status トピックのペイロードと同じ型）。復旧・突き合わせ用
  rpc GetGuestSnapshot(GetGuestSnapshotRequest) returns (GuestStatus);
  rpc GetEventOverview(GetEventOverviewRequest) returns (EventOverview);
}

service ObservationSettingsService {
  rpc GetObservationSettings(GetObservationSettingsRequest) returns (GetObservationSettingsResponse);
  rpc UpdateObservationSettings(UpdateObservationSettingsRequest) returns (UpdateObservationSettingsResponse);
}

// ---- 計測値 ----

// 計測値: 観測点からの生データ（観測スコアの供給源）
message Measurement {
  string observation_point_id = 1;  // source=EDGE の計測単位。source=QR のときは空
  google.protobuf.Timestamp window_start = 2;
  google.protobuf.Timestamp window_end = 3;
  int32 count_in = 4;   // ウィンドウ内の流入計上
  int32 count_out = 5;  // ウィンドウ内の流出計上。source=QR のときは 0
  MeasurementSource source = 6;
  string qr_location_id = 7;  // source=QR のとき必須（設置箇所。所有はグラフ編集の QrLocation）。source=EDGE のときは空
  optional double mean_detected_people = 8;  // ウィンドウ内のエリア内検知人数（この観測点のエリアの中で検知した人数。検知フレームごとの人数の平均。人）。0 以上の有限値。検知フレームが 0 のウィンドウでは省く
}

enum MeasurementSource {
  MEASUREMENT_SOURCE_UNSPECIFIED = 0;
  MEASUREMENT_SOURCE_EDGE = 1;  // 観測ページ端末の人検知・追跡
  MEASUREMENT_SOURCE_QR = 2;    // QR（設置箇所×種類ごとの発行 URL）由来の人数計上
}

message ReportMeasurementsRequest {
  string event_id = 1;
  string edge_device_id = 2;  // QR 由来の場合は空
  repeated Measurement measurements = 3;
  string tenant_id = 4;  // QR 由来（edge_device_id が空）の場合は必須。エッジ端末由来の場合は省略してよい
}
message ReportMeasurementsResponse {
  int32 accepted_count = 1;  // この要求で新たに受理した計測値の数。受理済みの組（ADR-0090）の再送は数えない
}

// ---- エッジ端末・観測点 ----

// エッジ端末: 観測ページ端末（Webカメラ＋PC等）またはカメラ端末（ESP32等）
message EdgeDevice {
  string edge_device_id = 1;  // 公開 ID（ランダムな 16 文字 hex）。観測ページ端末では URL に載る
  string event_id = 2;
  string name = 3;
  repeated ObservationPoint observation_points = 4;  // 観測ページ端末 ∋ 観測点（0個以上）。カメラ端末は常に空
  bool unregistered = 5;  // 登録解除済み（論理削除）。識別子は保持
  google.protobuf.Timestamp last_heartbeat_at = 6;  // 最後に Heartbeat を受けた時刻。一度も受けていなければ未設定。カメラ端末は常に値を持たない
  optional bool online = 7;  // 稼働中（WebRTC で待ち受け中）。観測ページ端末だけに設定し、カメラ端末は値を持たない
  EdgeDeviceKind kind = 8;  // 観測ページ端末またはカメラ端末
  repeated CameraLink camera_links = 10;  // 観測ページ端末とカメラ端末の紐づけ
  CameraTransport camera_transport = 11;  // カメラ端末の映像方式。観測ページ端末と未申告のカメラ端末は UNSPECIFIED
}

enum EdgeDeviceKind {
  EDGE_DEVICE_KIND_UNSPECIFIED = 0;
  EDGE_DEVICE_KIND_OBSERVATION_PAGE = 1;  // 観測ページを開く推論デバイス
  EDGE_DEVICE_KIND_CAMERA = 2;             // ESP32 などの映像ソース端末
}

// カメラ端末の映像方式。ファームウェアで固定され、初期設定のときに Web Serial で申告される
enum CameraTransport {
  CAMERA_TRANSPORT_UNSPECIFIED = 0;       // 未申告。JPEG と同じに扱う
  CAMERA_TRANSPORT_JPEG_DATACHANNEL = 1;  // jpeg DataChannel で JPEG を送る
  CAMERA_TRANSPORT_H264_TRACK = 2;        // H.264 の映像トラックで送る
}

message CameraLink {
  string camera_edge_device_id = 1;                  // カメラ端末の公開 ID
  string observation_point_id = 2 [deprecated = true]; // 使用しない。常に空
  string observation_page_edge_device_id = 3;        // このカメラが映像を供給する観測ページ端末
}

// 観測点: 計測対象（ポイント／ルート）ごとの計測単位。グラフ要素との関連はグラフ編集が保持
message ObservationPoint {
  string observation_point_id = 1;
  string name = 2;
  bool enabled = 3;  // 観測不能化＝false（カメラ方式のみ）
  MeasurementMethod method = 4;
}

// 計測方式: 観測点がどう計測するか。悉皆性が異なる
enum MeasurementMethod {
  MEASUREMENT_METHOD_UNSPECIFIED = 0;
  MEASUREMENT_METHOD_CAMERA = 1;  // 観測ページ端末の人検知。悉皆計測
  MEASUREMENT_METHOD_QR = 2;      // QR 設置箇所の読み取り。悉皆でない
}

message RegisterEdgeDeviceRequest {
  string event_id = 1;
  string name = 2;
  EdgeDeviceKind kind = 4;                              // 観測ページ端末またはカメラ端末。未指定は観測ページ端末として扱う
  string linked_observation_point_id = 5 [deprecated = true];           // 使用しない
  string linked_observation_page_edge_device_id = 6;                     // カメラ端末を紐づける観測ページ端末1つ
  reserved 3;
  reserved "observation_point_names";
}
message RegisterEdgeDeviceResponse {
  EdgeDevice device = 1;
  string observation_page_path = 3;  // 観測ページ端末のみ。発行 URL のパス（edge_device_id を含む）。ホストは管理 UI が付ける。カメラ端末は空
  reserved 2;
  reserved "observation_page_url";
}
message UnregisterEdgeDeviceRequest {
  string event_id = 1;
  string edge_device_id = 2;
}
message ReportCameraTransportRequest {
  string event_id = 1;
  string edge_device_id = 2;             // カメラ端末の公開 ID
  CameraTransport camera_transport = 3;  // UNSPECIFIED は invalid_argument
}
message ListEdgeDevicesRequest {
  string event_id = 1;
  bool include_unregistered = 2;  // 既定は false（解除済みを返さない）
}
message ListEdgeDevicesResponse {
  repeated EdgeDevice devices = 1;  // 観測点（enabled 含む）を内包
}
message ListEdgeDeviceObservationPointsRequest {
  string event_id = 1;
  string edge_device_id = 2;
}
message ListEdgeDeviceObservationPointsResponse {
  repeated ObservationPoint observation_points = 1;
}
message AddObservationPointRequest {
  string event_id = 1;
  string edge_device_id = 2;  // 観測ページ端末の公開 ID
  string name = 3;            // 空は invalid_argument。前後の空白を除いて同じ端末の観測点と重なれば already_exists
}
message AddObservationPointResponse {
  ObservationPoint point = 1;  // カメラ方式の観測点
}
message HeartbeatRequest {
  string event_id = 1;
  string edge_device_id = 2;
  repeated string active_observation_point_ids = 3;
}
message HeartbeatResponse {}

message UpdateObservationPointConfigRequest {
  string event_id = 1;
  string observation_point_id = 2;
  string name = 3;
  bool enabled = 4;
}

// ---- 手動介入・運用状態の変更 ----

// ゲート開閉: スタッフ操作を本サービスが直接受ける。次回の局所行列誘導の入力に反映
message OperateGateRequest {
  string event_id = 1;
  string gate_point_id = 2;
  bool open = 3;
  optional double service_rate_config = 4;  // 設定値（人/分）。ハイブリッド出所の既定側
}
message OperateGateResponse {}

message ToggleDangerFlagRequest {
  string event_id = 1;
  tolo.kernel.v1.DangerFlag flag = 2;
}
message ToggleDangerFlagResponse {}

message RegisterScheduleEventRequest {
  string event_id = 1;
  google.protobuf.Timestamp scheduled_at = 2;
  repeated string related_point_ids = 3;
  string note = 4;
}
message RegisterScheduleEventResponse {}

message ReportCongestionRequest {
  string event_id = 1;
  oneof target {
    string point_id = 2;
    string route_id = 3;
  }
  CongestionLevel level = 4;
}
message ReportCongestionResponse {}

// Flow へは OptimizeRequest.events に本サービスが変換して渡す（観測が ACL として翻訳。対応する種類は実装フェーズで確定する）
enum CongestionLevel {
  CONGESTION_LEVEL_UNSPECIFIED = 0;
  CONGESTION_LEVEL_LOW = 1;
  CONGESTION_LEVEL_MID = 2;
  CONGESTION_LEVEL_HIGH = 3;
}

message CorrectQueueRequest {
  string event_id = 1;
  string queue_id = 2;
  optional double corrected_length_people = 3;  // 行列長（人数）の補正
  optional int32 corrected_lane_count = 4;      // レーン数の補正
}
message CorrectQueueResponse {}

// スタッフが採ったルートの向き。両通行のルートにだけ一方通行を設定できる
message SetRouteDirectionRequest {
  string event_id = 1;
  string route_id = 2;
  RouteDirection direction = 3;
}
message SetRouteDirectionResponse {}

enum RouteDirection {
  ROUTE_DIRECTION_UNSPECIFIED = 0;
  ROUTE_DIRECTION_BOTH_WAYS = 1;  // 両通行。保存した向きを消す
  ROUTE_DIRECTION_FROM_TO = 2;    // ルートの from のポイントから to のポイントへの一方通行
  ROUTE_DIRECTION_TO_FROM = 3;    // ルートの to のポイントから from のポイントへの一方通行
}

// スタッフが閉じたルート。閉じたルートは最適化の要求で無効のエッジとして送る（ADR-0173）
message SetRouteRestrictionRequest {
  string event_id = 1;
  string route_id = 2;
  bool closed = 3;  // true で閉じる。false で開け直す
}
message SetRouteRestrictionResponse {}

// ---- 状況参照 ----

message GetGuestSnapshotRequest {
  string event_id = 1;
}

// ゲスト向け状況: レベル化した混雑・行列状況と集約案内のみ（生スコア・誘導提案・表示名は含まない。表示名の付与とゲスト向け文言化は Guest Service）
// guest-status トピックのペイロード（publish 元: 本サービス。購読: Guest Service）。GetGuestSnapshot の応答にも使う
message GuestStatus {
  string event_id = 1;
  uint64 sequence = 2;  // push ごとに単調増加（契機はスナップショット確定・行列状態更新）。新旧判定に使用
  google.protobuf.Timestamp taken_at = 3;
  repeated CrowdStatus crowd = 4;   // 混雑状況
  repeated QueueStatus queues = 5;  // 行列状況（どの行列がなんの行列か・折り返し・待ち時間・並び先案内）
}

message CrowdStatus {
  oneof target {
    string point_id = 1;
    string route_id = 2;
  }
  CrowdLevel level = 3;
  bool danger = 4;  // 危険箇所・危険フラグの表示
}
// ゲスト向け表示レベル。入力用の CongestionLevel とは別の型（ゲストに露出する表示言語）
enum CrowdLevel {
  CROWD_LEVEL_UNSPECIFIED = 0;
  CROWD_LEVEL_LOW = 1;
  CROWD_LEVEL_MID = 2;
  CROWD_LEVEL_HIGH = 3;
}

message QueueStatus {
  string queue_id = 1;
  repeated string gate_point_ids = 2;  // 行列が属するゲート。「なんの行列か」の表示名は Guest Service が導出して付与
  double wait_time_minutes = 3;  // 待ち時間
  int32 turnaround_count = 4;    // 折り返し
  repeated string recommended_gate_point_ids = 5;  // 並び先案内（集約案内のみ）
}

message GetEventOverviewRequest {
  string event_id = 1;
}

// スタッフ向け詳細状況（ビュー。テナントの enum EventStatus＝イベント状態との同名衝突を避けて EventOverview とする）
message EventOverview {
  tolo.kernel.v1.ObservationSnapshot snapshot = 1;
  repeated tolo.kernel.v1.RiskLocation risks = 2;
  repeated tolo.kernel.v1.DangerFlag danger_flags = 3;
  repeated FlowElementState flow_element_states = 4;  // 最新の判定の観測要素ごとの状態
  repeated FlowWarning flow_warnings = 5;             // 最新の判定の警告
  FlowCycle latest_flow_cycle = 6;                    // 最新の判定。判定がまだなければ未設定
  FlowCycle last_optimized_flow_cycle = 7;            // 提案を出した最後の判定。なければ未設定
  repeated RouteControlState route_controls = 8;      // 現在の版のルートごとの向き、容量ヒント、閉鎖。グラフを読めないときは空（ADR-0172、ADR-0173）
  // 行列状態のフィールドは意図的に未宣言（参考 proto の範囲外とし、実装フェーズで宣言する）
  // 宣言するときも tolo.flow.v1／tolo.line.v1 の型は使わない（本 RPC は Service Gateway を経由してスタッフアプリと管理 UI へ返す）
}

// ルートの向き、容量ヒント、閉鎖。運営者とスタッフが提案を採るかを決めるために読む
message RouteControlState {
  string route_id = 1;
  tolo.kernel.v1.DirectionAttribute direction_attribute = 2;  // グラフの方向属性
  bool direction_changeable = 3;                             // 方向変更可
  RouteDirection current_direction = 4;  // 今の向き（保存した向き）。保存していない両通行のルートは BOTH_WAYS、グラフで一方通行のルートは FROM_TO
  optional RouteCapacity capacity = 5;   // Flow へ送る容量ヒント。容量がまだ分からないルートでは未設定
  RouteRestriction restriction = 6;  // ルートの閉鎖。SetRouteRestriction を受けていないルートでは未設定（ADR-0173）
}

// ルートの閉鎖。最後に SetRouteRestriction で変えた状態
message RouteRestriction {
  bool closed = 1;                               // 閉じている
  string operated_by = 2;                        // 最後に閉じたか開け直したユーザー
  google.protobuf.Timestamp operated_at = 3;     // その時刻（サーバーの時刻）
}

message RouteCapacity {
  double value = 1;                // 容量ヒント（人/分）
  RouteCapacitySource source = 2;  // 値の出どころ
}

enum RouteCapacitySource {
  ROUTE_CAPACITY_SOURCE_UNSPECIFIED = 0;
  ROUTE_CAPACITY_SOURCE_ENTERED = 1;      // 運営者がグラフで入れた値
  ROUTE_CAPACITY_SOURCE_DANGER_FLAG = 2;  // 危険フラグを立てた時点の流量の最小
  ROUTE_CAPACITY_SOURCE_HISTORY = 3;      // イベントで最初に得た流量の自己 P90 の 2 倍（方向変更可のルートだけ）
  ROUTE_CAPACITY_SOURCE_QUEUED_THROUGHPUT = 4;  // 停滞警戒の条件が成り立っていたサイクルの通過量から求めた値（方向変更可でないルートだけ）
}

// 観測要素ごとの状態。Flow の ElementStateRecord を写し、target_key をポイントかルートの識別子へ戻す
message FlowElementState {
  string target_key = 1 [deprecated = true];      // Flow の target_key（edge:<id>／node:<id>）そのまま。非推奨だが値は入れる
  FlowObservationState observation = 2;
  FlowHistoryTier history = 3;
  int32 line_points = 4;
  repeated FlowJudgement skipped = 5;
  oneof target {
    string point_id = 6;
    string route_id = 7;
  }
}

// 警告。Flow の Warning を写し、context の値は文字列にする
message FlowWarning {
  FlowWarningCode code = 1;
  map<string, string> context = 2;
}

// 流れの判定 1 回分の結果と理由。Flow の応答の verdict と診断から写す
message FlowCycle {
  FlowVerdict verdict = 1;                        // Flow の Verdict と同じ値の並び（FLOW_ を前に付ける）
  google.protobuf.Timestamp judged_at = 2;        // 判定に使ったスナップショットの窓の終わり（Flow の server_time）
  repeated FlowTriggerEvidence trigger_evidences = 3;
  repeated FlowFallback fallbacks = 4;
  optional double reproduction_error = 5;         // 需要の推定から再現した流量と観測流量のずれ（観測流量に対する比）。Flow の feedback_values.forecast_summary.reproduction_error。需要予測のサマリがない判定では未設定
  FlowProposals proposals = 6;                    // 判定が OPTIMIZED のときの提案。ほかの判定では未設定。現在の版にないルートの提案は入れない（ADR-0172）
}

// Flow の最適化結果の提案。Flow の型を使わずに写し、エッジをルートの識別子へ、エッジ端点の向きをルートの from→to の向きへ戻す
message FlowProposals {
  repeated FlowDirectionProposal direction_proposals = 1;      // 方向の提案。KEEP は含めない
  repeated FlowRestrictionProposal restriction_proposals = 2;  // 通行制限の提案。CLOSE と、limit_ratio が 1 未満の LIMIT だけを入れる。いま閉じているルートへの CLOSE は入れない。機能2 が無効なら空（ADR-0173）
  repeated FlowDetourProposal detour_proposals = 3;            // 迂回経路
}

message FlowDirectionProposal {
  string route_id = 1;
  RouteDirection proposed_direction = 2;  // 採るときに SetRouteDirection へ渡す向き
  FlowDirectionChange change = 3;
  double confidence = 4;
}

enum FlowDirectionChange {
  FLOW_DIRECTION_CHANGE_UNSPECIFIED = 0;
  FLOW_DIRECTION_CHANGE_CONVERT_ONE_WAY = 1;  // 一方通行化
  FLOW_DIRECTION_CHANGE_RELEASE_ONE_WAY = 2;  // 一方通行の解除
  FLOW_DIRECTION_CHANGE_FLIP_ONE_WAY = 3;     // 一方通行の反転
}

message FlowRestrictionProposal {
  string route_id = 1;
  FlowRestrictionAction action = 2;
  optional double limit_value = 3;  // action=LIMIT のときの上限（人/分）
  FlowRestrictionReason reason = 4;
  double confidence = 5;
  optional double limit_ratio = 6;  // action=LIMIT のときの上限を、制限するルートの今回の流量に対する割合で表した値
}

enum FlowRestrictionAction {
  FLOW_RESTRICTION_ACTION_UNSPECIFIED = 0;
  FLOW_RESTRICTION_ACTION_CLOSE = 1;   // 通行止め
  FLOW_RESTRICTION_ACTION_LIMIT = 2;   // 流入制限
  FLOW_RESTRICTION_ACTION_RESUME = 3;  // 解除。GetEventOverview では返さず、Operation へも渡さない（ADR-0173）
}

enum FlowRestrictionReason {
  FLOW_RESTRICTION_REASON_UNSPECIFIED = 0;
  FLOW_RESTRICTION_REASON_UNDRAINABLE_STAGNATION = 1;  // 排出できない停滞
  FLOW_RESTRICTION_REASON_RESIDUAL_STAGNATION = 2;     // 最適化後も残る停滞
  FLOW_RESTRICTION_REASON_PUNCTURE = 3;                // パンク
  FLOW_RESTRICTION_REASON_DANGER_UPSTREAM = 4;         // 危険箇所の上流
  FLOW_RESTRICTION_REASON_OVERLOAD = 5;                // 過負荷
}

message FlowDetourProposal {
  string origin_route_id = 1;
  repeated string route_ids = 2;  // 迂回経路（順序つき）
  double confidence = 3;
}

// 判定の根拠。Flow の TriggerEvidence を写し、エッジとノードの識別子をルートとポイントの識別子へ戻す
message FlowTriggerEvidence {
  FlowTriggerEvidenceSource source = 1;           // Flow の TriggerEvidenceSource と同じ値の並び
  google.protobuf.Timestamp occurred_at = 2;
  oneof target {
    string point_id = 3;
    string route_id = 4;
  }
  optional double metric_value = 5;               // 観測値。キューにあったトリガーでは未設定
  optional double threshold_value = 6;
  optional double duration_min = 7;
  bool queued = 8;                                // 判定の時点で Flow のキューにあったトリガー。occurred_at は最後に発火した時刻
}

// 適用したフォールバック。Flow の FallbackRecord を写し、affected_targets をポイントとルートの識別子へ戻す
message FlowFallback {
  FlowFallbackKind kind = 1;                      // Flow の FallbackKind と同じ値の並び
  string reason = 2;
  repeated string affected_point_ids = 3;
  repeated string affected_route_ids = 4;
}

// ---- 観測設定値 ----

// イベント種別: イベントの性質。履歴がどれだけたまっているかは表さない
enum EventType {
  EVENT_TYPE_UNSPECIFIED = 0;
  EVENT_TYPE_SHORT_TERM = 1;  // 短期（会期が数日に満たない）
  EVENT_TYPE_LONG_TERM = 2;   // 長期（会期が数日以上。常設を含む）
}

// 観測設定値: イベント単位
message ObservationSettings {
  int32 history_window_days = 1;  // Flow／Line へ同梱する履歴を切り出す期間（日）。既定 30
  EventType event_type = 2;
  bool restriction_proposals_enabled = 3;  // 通行制限の提案（Flow の機能2）を使う。既定 false（ADR-0173）
}

message GetObservationSettingsRequest {
  string event_id = 1;
}
message GetObservationSettingsResponse {
  ObservationSettings settings = 1;
}
message UpdateObservationSettingsRequest {
  string event_id = 1;
  ObservationSettings settings = 2;
}
message UpdateObservationSettingsResponse {
  ObservationSettings settings = 1;
}
```

## 補足

- 自テナントの計測値のみ収集・永続化（クロステナント集約は参照値集約が担う）
- 永続化先は PostgreSQL の時系列テーブル（パーティション分割）とし、本コンテキスト内部の実装詳細とする
  列指向 DWH（BigQuery／ClickHouse 等）への移行の余地は残し、分岐条件を超えたときに検討する。分岐条件の初期値は「履歴切り出しクエリの p95 が数百 ms を超える、または対象テーブルが数億行規模に達する」のいずれかとし、実測にもとづき運用で調整する
  格納対象: 計測値、観測スナップショット、最適化履歴（提案・判定）、検知状態、行列状態、フィードバック値（ADR-0153）、Flow の診断（観測要素ごとの状態、警告、判定の根拠、適用したフォールバック。ADR-0131、ADR-0150）
  tenant_id／event_id で分割し、保護境界の強制点を本サービスに集約する
- `GetEventOverview` は、Flow の判定を最新のものと、提案を出した（verdict が OPTIMIZED の）最後のものの 2 つ返す（ADR-0150）。最新の判定が提案を出したものなら 2 つは同じ判定を指す
  管理画面で発火した理由と発火しなかった理由を読めるように、判定の根拠とフォールバックは Flow の診断の値を写す。キューにあったトリガーは観測値としきい値を持たない（Flow Control）
  Flow のエッジとノードの識別子、`target_key`、`affected_targets` は、ルートとポイントの識別子へ戻して返す（ADR-0076）。`node:<id>` はポイント、`edge:<id>` と接頭辞のない識別子はルートとし、識別子が空のものは返さない
  `FlowTriggerEvidence.queued` は Flow の `TriggerEvidence.queued` を写す。Flow の診断がこの欄を持たないときは、観測値を持たない急増、停滞警戒、パンクを `queued` とし、危険フラグ、`QUEUE_DIVERSITY`、`QUEUE_EXPIRED`、`ONE_WAY_REVIEW` は `queued` としない。発火したか保留したかは `queued` と判定の `verdict` から読む
  観測要素ごとの状態と警告は最新の判定のものだけを返す
  `FlowCycle.reproduction_error` は保存した Flow のフィードバック値の `forecast_summary.reproduction_error` を写す（ADR-0153）。Flow は残差で推定を縮退させず、本サービスもしきい値で判定せずに値のまま返す。需要予測のサマリは提案を出した判定にだけあるため、提案を出さなかった判定では未設定になる
- Flow／Line への履歴の切り出し・同梱は本サービスの責務。Flow へは同一イベントの観測値から計算した統計と時系列（`OptimizeRequest.history_digest`）と前回の最適化結果（`previous_result`）を、Line へは履歴一式（`GuideQueuesRequest.history`）を渡す
  Flow／Line は永続化層を直接参照しない
- Flow へ渡す `detection_state` と `previous_result` は、保存した Flow の結果から次のように選ぶ（`design/flow_control/flow_control_external_integration_v0.md` §3.2.8。ADR-0173）
  `detection_state` は、判定によらず最後に保存した結果のものを渡す
  `previous_result` は、判定が `OPTIMIZED` の結果のうち最後に保存したものを渡す。そのような結果がなければ渡さない。経過時間では外さない
  その結果を求めたときの公開したグラフの版が今の版と異なるときは渡さない。版を記録する前に保存した結果も、版が異なるものとして扱う
  その結果の `server_time` より後に、いずれかの対象の観測点の組み合わせが変わったときは渡さない。初めて現れた対象の組み合わせは、変わったものとして扱わない
  `previous_result` を入れた要求に Flow が `invalid_argument` を返したときは、`previous_result` を外して 1 回だけ送り直し、その応答の結果を保存する
  `previous_result` を渡さないサイクルでは、Flow の機能2 の `RESUME` と境界制御の `RESUME` は判定の材料を持たないので出ない
- 観測設定値（`ObservationSettings`）はイベント単位で本サービスが持つ。`history_window_days` は Flow／Line へ同梱する履歴を切り出す期間、`event_type` はイベントの性質、`restriction_proposals_enabled` は通行制限の提案を使うかを表す
  イベントの作成は Tenant Management から同期しない。観測設定値を保存していないイベントには、`GetObservationSettings` が既定値（`history_window_days = 30`、`EVENT_TYPE_UNSPECIFIED`、`restriction_proposals_enabled = false`）を返す
  `UpdateObservationSettings` は3つの項目をまとめて置き換える。`restriction_proposals_enabled` を入れない要求は false を設定する。`history_window_days` が1未満の場合と、`event_type` が `EVENT_TYPE_UNSPECIFIED` の場合は `invalid_argument` を返す
  `history_window_days` か `restriction_proposals_enabled` が変わったときは ObservationSettingsChanged、`event_type` が変わったときは EventTypeAssigned が成立する
  既定値の30日は、実測にもとづき運用で調整する前提の初期値である。観測設定値に新しい項目を足すのは、必要が生じた時点とする
- Flow へ送る `OptimizeRequest.event_context.term` は、イベントの性質（短期＝会期が数日に満たないイベント、長期＝会期が数日以上にわたるイベント）を表し、本サービスがイベント種別から決める。境界の日数は定めず、管理者が会期から種別を選ぶ。`EVENT_TYPE_LONG_TERM` は `EVENT_TERM_LONG`、`EVENT_TYPE_SHORT_TERM` と種別が未設定のイベントは `EVENT_TERM_SHORT` として送る
  未設定を短期として扱うのは、性質の分からないイベントのフィードバック値を、長期イベントの参照値に混ぜないためである
  履歴がどれだけたまっているかは `event_context.available_history_hours` だけで表し、本サービスが保存している履歴の期間から求める
- Flow へ渡すグラフと観測値は、本サービスが共有カーネルの型から Flow 独自の型（`tolo.flow.v1`）へ変換する（Flow Control）
  入退出点は、共有カーネルの `Point.boundary` を Flow の `Node.boundary` へそのまま写す。入退出点の開閉は `boundary.active` で伝え、`Node.enabled`（ノード自体の有効無効）には反映しない
- ルートの向きは、スタッフが `SetRouteDirection` で採ったものをイベントとルートごとに本サービスが保存する（ADR-0170）
  両通行のルートで向きを保存したものは、Flow の `Edge` を事前制約 `BIDIRECTIONAL_PRIOR`、現在の向き `A_TO_B`（`FROM_TO`）か `B_TO_A`（`TO_FROM`）として送る。保存していない両通行のルートは `BIDIRECTIONAL_PRIOR` と `BIDIRECTIONAL`、グラフで一方通行に作ったルートは `ONEWAY_A_TO_B_PRIOR` と `A_TO_B` で送る
  `ROUTE_DIRECTION_BOTH_WAYS` は保存した向きを消す。グラフで一方通行に作ったルートに `FROM_TO` か `TO_FROM` を指定したときは `failed_precondition`、グラフにないルートは `not_found`、`ROUTE_DIRECTION_UNSPECIFIED` は `invalid_argument` を返す
  Flow の方向の提案は自動では採らない。運営者かスタッフが採ると決めたときに、スタッフアプリか管理 UI が `SetRouteDirection` を呼ぶ
  方向変更可でない両通行のルートにも一方通行を保存できる。そのルートは Flow の `Edge.direction_changeable` を false として送るので、Flow は見直しも解除もしない。両通行に戻すには `ROUTE_DIRECTION_BOTH_WAYS` を指定する
- Flow へ送るエッジの方向変更可（`Edge.direction_changeable`）は、グラフのルートの方向変更可（`Route.direction_changeable`）をそのまま写す（ADR-0178）。Flow は、方向変更可で容量ヒントを持つエッジにだけ一方通行化と解除を提案する
- Flow へ送る容量ヒント（`Edge.capacity_hint`）は、方向変更可かどうかによって次のうち最初に得られるものとする。どれもないルートには入れない（ADR-0172、ADR-0178）
  方向変更可のルート: 1. グラフで入れた容量ヒント（`Route.capacity_hint`）、2. そのイベントの間にそのルートで危険フラグを立てたときに記録した流量のうち最も小さいもの、3. 後に述べる方法で保存した流量の自己 P90 の 2 倍
  方向変更可でないルート: 1. グラフで入れた容量ヒント、2. 危険フラグを立てたときに記録した流量のうち最も小さいもの、3. そのイベントで、そのルートの停滞警戒の条件が成り立っていたサイクルの通過量（方向別なら両向きの和）から求めた値。流量の自己 P90 の 2 倍は使わない
  3 の値の求め方（停滞警戒の条件が成り立っていたサイクルの見分け方、統計量、必要なサイクル数、値を固定するか更新するか）は実装フェーズで確定する
  危険フラグを立てたときの流量は、立てた時点で最新の観測スナップショットのルートの流量（方向別なら両向きの和）とする。記録する条件は下の危険フラグの項による。記録した値はフラグを下げても残す
  流量の自己 P90 は、イベントとルートごとに、履歴の要約で初めて求められたサイクルの値を 2 倍して保存し、イベントの間は更新しない。方向変更可かどうかによらず保存する
  初めて求められた流量の自己 P90 が 0 でも、その値を保存し、更新しない。保存した値が 0 のルートは、そのイベントでは履歴による容量ヒントを持たない
  ルートに `SENSOR_SET_CHANGED` を送るときは、そのルートで記録した危険フラグの流量と、保存した流量の自己 P90 の 2 倍と、通過量から求めた値を捨てる。いま立っている危険フラグの流量も捨て、そのフラグは容量なしで立ったままにする。流量の自己 P90 と通過量から求めた値は、新しい観測点の組み合わせで再び求められたときに保存し直す
- 危険フラグ（`ToggleDangerFlag`）は、イベントと対象（ポイントかルート）ごとに本サービスが保存する
  立てたときは、立てた時刻と、立てた時点で最新の観測スナップショットの値を保存する。ルートは上の流量、ポイントは人数スコアとする
  値は、そのスナップショットが対象の今の観測点の組み合わせで得た新しいものであるときだけ保存する。新しいとみなす基準は実装フェーズで確定する。値が `INVALID` か欠測のとき、0 以下のときも保存しない。値を保存しなくてもフラグは立てる
  立っている間、最適化の要求で、ルートは Flow の `Edge.danger_flag` を true にし、保存した流量を `Edge.danger_flow_capacity` に入れる。ポイントは `Node.danger_flag` を true にし、保存した人数スコアを `Node.danger_capacity` に入れる。値を保存していなければ容量の欄を入れない
  立ち上げと立ち下げは、それぞれ最適化の要求の `events` に `DANGER_FLAG_UP` と `DANGER_FLAG_DOWN` として 1 回だけ入れる。時刻の範囲では選ばず、フラグごとに送ったかどうかを記録し、まだ送っていないものを次の要求に入れる
  立っている対象に立てる要求と、立っていない対象に下げる要求は、何も変えずに成功を返す。`flag` の対象が空なら `invalid_argument` を返す。立てる要求は現在の版のグラフにない対象なら `not_found` を返す。下げる要求は、対象が現在の版のグラフになくても、立っているフラグを下げる。現在の版のグラフにない対象のフラグと、その立ち上げと立ち下げは Flow へ送らない
  `DangerFlag.operated_by` と `operated_at` には要求の値を使わず、呼び出したユーザーとサーバーの時刻を入れる。`GetEventOverview.danger_flags` は、いま立っている危険フラグを返す
- 通行制限の提案（Flow の機能2）は、`restriction_proposals_enabled` が true のイベントでだけ使う（ADR-0173）
  true のイベントでは、最適化の要求で `config.restriction_proposal_enabled` を true、`config.tau_danger_threshold` を 1.5 とし、履歴の要約の窓の系列に `directional_flow_samples` を入れる。しきい値 1.5 は本サービスの定数で、観測設定値に出さない
  `directional_flow_samples` はルートごとに、窓の系列の流量（`flow_samples`）と同じ観測スナップショットの方向別の流量から作る。from→to の流量を `A_TO_B`、to→from の流量を `B_TO_A` の系列とする
  false のイベントでは `config.restriction_proposal_enabled` を false として送り、しきい値と `directional_flow_samples` を送らない。下のルートの閉鎖は切り替えによらず送る。上の `previous_result` の選び方を除くと、最適化の要求が ADR-0173 の前と同じになるのは、閉じたルートがなく、開閉のイベントもないときである
- ルートの閉鎖（`SetRouteRestriction`）は、イベントとルートごとに本サービスが保存する（ADR-0173）
  閉じているかどうかと、最後に変えた操作者と時刻を保存する。操作者と時刻には、呼び出したユーザーとサーバーの時刻を入れる
  `route_id` が空なら `invalid_argument` を返す。閉じる要求は、ルートが現在の版のグラフになければ `not_found` を返す。閉じているルートに閉じる要求は何も変えずに成功を返す
  開け直す要求（`closed = false`）は常に成功する。閉じていないルートと、現在の版のグラフにないルートでも成功を返す。閉じているルートは開け、操作者と時刻を記録する
  開け直すかどうかはスタッフが決める。本サービスは自動では開けない。Flow の `RESUME` も開け直す契機にしない
  閉じているルートは、`restriction_proposals_enabled` によらず、最適化の要求で Flow の `Edge.enabled = false` として送る。要求を組み立てるときに重ねるだけで、公開したグラフは変えない。現在の版のグラフにないルートの閉鎖と、その `DISABLE` と `ENABLE` は送らない
  ルートごとに Flow へ最後に送った開閉を記録し、要求で送る開閉がその記録と異なるときは、閉じるなら `DISABLE`、開けるなら `ENABLE` を、対象を `edge:<route_id>` として `events` に 1 回入れる。記録は最適化の結果を保存できたときに更新する。開け直したルートは、`ENABLE` を受けた Flow がウォームアップ（60 分。`available_history_hours` が 4 時間未満なら 15 分以下。ADR-0159）を始める。ウォームアップの間も危険フラグの立ち上げ（`DANGER_FLAG_UP`）によるトリガーは発火する
  閉鎖は観測点の組み合わせによらない通路の状態なので、`SENSOR_SET_CHANGED` を送っても捨てない
  `SetRouteRestriction` は `restriction_proposals_enabled` によらず受け付ける
- `GetEventOverview` は、運営者とスタッフが今の提案と通路の状態を見て提案を採るための画面に使う（ADR-0172）
  `FlowCycle.proposals` は、保存した Flow の最適化結果から、判定が `OPTIMIZED` のときだけ写す。今の提案は `last_optimized_flow_cycle` の提案で、その時刻は `judged_at` である
  `FlowCycle.proposals` には、現在の版のグラフにないルートの提案を入れない。画面は提案を `route_controls` と突き合わせて読む
  `route_controls` は現在の版のルートをすべて返す。グラフを読めないときは、エラーにせず空で返す。`capacity` は、次回の最適化の要求で送る容量ヒントとその出どころを返す
  提案の採否は保存しない。採った向きは `SetRouteDirection` で保存し、画面は `current_direction` と提案の向きを比べて採ったかどうかを読む
  `FlowCycle.proposals.restriction_proposals` には、`CLOSE` と、`limit_ratio` が 1 未満の `LIMIT` だけを入れる。`limit_ratio` のない `LIMIT` と `RESUME` は入れない（ADR-0173）。いま閉じているルートへの `CLOSE` も入れない。スタッフアプリと管理 UI は同じ提案を読む
  `CLOSE` を採るときは `SetRouteRestriction` で閉じ、画面は `route_controls` の `restriction` から閉じたかどうかを読む。`LIMIT` は採ったことを保存せず、上限を今の流量に対する割合（`limit_ratio`）で示す
  Operation の `RequestProposalDelivery` へ写す通行制限の提案も、`RESUME` と、`limit_ratio` がないか 1 以上の `LIMIT` を除く（ADR-0173）。閉じているルートへの `CLOSE` と現在の版のグラフにないルートの提案は、`GetEventOverview` だけで除く
  保存する最適化の結果は絞り込まない。次の `previous_result` には Flow が出した提案がすべて入る
- Flow／Line の型（`tolo.flow.v1`／`tolo.line.v1`）を使うのは本サービスだけである。本サービスは Flow／Line と他サービスの間の腐敗防止層として、次の経路で型を変換する
  - Operation.RequestProposalDelivery: Flow の最適化結果（`OptimizeResponse.optimization_result`）を `tolo.operation.v1.FlowProposals` へ、Line の応答（`GuideQueuesResponse`）を `tolo.operation.v1.LineGuidance` へ変換する。Line の `guest_digest` は含めない。Flow の提案は変換して重要度、方向、通行制限、迂回、境界制御のどれも残らなければ送らない
  - Operation.RecordFeedbackValues: Flow のフィードバック値（`OptimizeResponse.feedback_values`）を `tolo.operation.v1.FeedbackValues` へ変換する。`feedback_values` のない応答では呼ばない（ADR-0156）
  - Reference Aggregation.GetReferenceValues: 応答の `tolo.refagg.v1.ReferenceValue` を Flow の参照値（`OptimizeRequest.references`）へ変換する
  変換では、Flow／Line の識別子（ノード・エッジ）をグラフ要素の識別子（`point_id`／`route_id`）へ、エッジ端点の向きをルートの from→to の向きへ戻す
  変換で値が落ちても、受け手の型は変わらないためエラーにならない。Flow／Line の enum の値がすべて変換先を持つことを、descriptor から値を列挙して確かめるテストを本サービスに置く
  Flow／Line への呼び出しは Service Gateway を経由しない直接呼び出しとし、Observation 以外から到達できないことをインフラ層で保証する（Flow Control、Line Control）。他のサービス間呼び出しは Service Gateway 経由のまま
- ゲスト向け状況の生成と `guest-status` トピックへの publish は本サービスの責務（スナップショット確定・行列状態更新を契機。sequence を単調増加で付与）
  publish する内容は状況（混雑・行列・並び先案内）の ID と数値のみ。表示名の付与・文言化は Guest Service の責務
  誘導提案はスタッフ向けで、Operation の配送（開＝Realtime／閉＝Notification）と `GetEventOverview` で届く
  Guest Service はアクセス時に本サービスへ問い合わせない（復旧時の GetGuestSnapshot を除く）
  publish の失敗は再試行不要（sequence による冪等性があるため、次回の publish で回復する。配信の再試行はブローカーに任せる）
  publish にはイベント単位の順序キーを付与する（トピック規約。spec-base/README.md）
  ペイロードの型（`GuestStatus`）は本サービスの package が定義し、Guest Service は本サービスの Go モジュールを import して復号する（ADR-0106）
- 対象イベントは全 RPC がリクエストの `event_id` で受け取る（spec-base/README.md の通信規約）。エッジ端末・観測点・QR 設置箇所を指定する RPC（ReportMeasurements、Heartbeat、ListEdgeDeviceObservationPoints、AddObservationPoint、UnregisterEdgeDevice、ReportCameraTransport、UpdateObservationPointConfig）も例外としない
  内部 JWT に `event_id` クレームがあればリクエストの `event_id` と突合し、不一致は `permission_denied` を返す
  リクエストが指す子資源（`edge_device_id`、`observation_point_id`、`Measurement.qr_location_id`）がリクエストの `event_id` に属さない場合も `permission_denied` を返す
  Guest Service からの QR 由来計上はマシン起点の `token_use=service` でクレームを持たないため、リクエストの `tenant_id` と `event_id` で対象テナント・イベントを受け取る（ADR-0093）
  本サービスは、`event_id` が `tenant_id` に属すること、`qr_location_id` が `event_id` に属することを検証し、満たさない場合は `permission_denied` を返す
  検証には `GetQrLocations` を使う。リクエストの `tenant_id` を渡し、グラフ編集がイベントの所属テナントと一致しないとして拒否したら、テナントとイベントの所属を満たさないとする。設置箇所の所属は、返った設置箇所に `qr_location_id` が含まれるかで確かめる
  `edge_device_id` が空で `tenant_id` も空の要求は `invalid_argument` を返す
  観測ページ端末由来の計上では、テナントを `event_access` のクレームから取る。リクエストに `tenant_id` があればクレームと突合し、不一致は `permission_denied` を返す
- グラフ要素の合成に使う観測点の組み合わせが前回の合成から変わったとき、本サービスは Flow へ `SENSOR_SET_CHANGED` を送り、そのグラフ要素の履歴の要約から変更前の標本を除く（Flow Control）
  初めて観測されたグラフ要素では送らない。故障や観測不能化から復帰しても、観測点の組み合わせが同じなら送らない
- 正準単位への正規化（人/分）は本サービスの責務。エッジはウィンドウ内の計上数を送る
  エリア内検知人数（`mean_detected_people`）は時点の人数を表す量であり、人/分へ換算せず人数のまま扱う。停滞量スコアと人数スコアの源泉になる
  エリア内検知人数は、観測点ごとのエリアの中で検知した人数とする（ADR-0132）。エリアは観測点ごとの多角形で、当面は流量のラインを挟む帯と同じ範囲とする。検知の位置はライン通過の判定と同じ足元（検知枠の下端の中央）とする
  エリアの外の人は、どの観測点にも数えない。観測点が 1 つしかないカメラでも同じとする
  エリアは、ラインと同じく観測ページ端末の端末設定に置く。本サービスはエリアを持たない
  エリアが重ならなければ、1 人の検知は 1 つの観測点にしか入らない
- 観測ページは、検知ラインごとに計上先の観測点の ID を端末設定に持つ（ADR-0137）。端末設定はラインとエリアと同じく観測ページ端末に置き、本サービスは持たない
  計測値の `observation_point_id`、エリアの観測点、Heartbeat の `active_observation_point_ids` は、この ID で決める。観測点の名前は表示にだけ使い、ラインとの対応には使わない
  カメラ端末の映像から計測する観測点も、この ID で決める。ESP カメラと PC カメラで扱いを変えない
- 観測ページ端末の映像ソースは、有効なカメラ端末の紐づけが1つ以上あれば ESP カメラ、なければその PC のカメラとする（ADR-0140）
  ESP カメラが紐づいている観測ページ端末は、その PC のカメラを使えない
  映像ソースは保存する設定ではなく、カメラの紐づけから決まる。観測ページは選択肢を表示し、使えない方を無効にする
- 同じグラフ要素に付いた複数の観測点は、方向別流量、停滞量スコア、人数スコア、占有量変化を観測点の間で平均して合成する。ルートとポイントで同じ規則とする（ADR-0134）
  ポイントの観測点は停滞しうる場所を俯瞰して見るものとする。ポイントの入口で流れを数える観測点は、そのポイントにつながるルートに付ける
  1 つの観測点の中の複数のラインは 1 つの断面を分けて数えるものとして、通過数を足す。QR 方式の観測点の計上も足す
- ポイントの占有量変化（`PointScore.occupancy_delta`）は、カメラ方式の観測点ごとに、直近 5 分に窓の終わりがある計測のエリア内検知人数の最小二乗の傾き（人/分）とし、観測点の間で平均する（ADR-0135）
  直近 5 分の計測が 2.5 分以上の幅にわたってそろわない観測点は平均から除き、どの観測点にもなければ欠測とする。ポイントのラインの通過数からは作らない
  合成に使う観測点の組み合わせは、計測が届いているかによらず、グラフ要素に付いた観測点で数える。観測点が欠けて残りで合成しても、`SENSOR_SET_CHANGED` を送らない
  同じ流れを 2 本のラインで切る配置や、別のカメラの視野が重なる配置では、エリアが重なりうる。観測ページは重なりを拒否せず、設置時に警告する。本サービスは重なりを Flow へ伝えない
- 観測点はグラフのポイントと1対1ではない。スコア算出時に紐づけ（グラフ編集所有）で変換
- 観測ページ端末の切断・登録解除は配下観測点の観測不能化に波及
  切断は Heartbeat 途絶で判定し、復帰すれば観測再開する（一時的）
  カメラ端末の切断・登録解除は観測点の観測不能化に波及しない。登録解除は接続委任とデバイス認可を失効させる
  ただし、多数の観測ページ端末の Heartbeat が同時に途絶えた間は、共有の経路（BFF、そのセッションのデータストア、Service Gateway の公開用）の障害の疑いとして、切断と観測不能化を保留する（ADR-0089）
  保留の判定は、稼働中だった全テナント・全イベントの観測ページ端末を母数とし、同じ判定の窓の中で途絶えた割合が閾値以上で、かつ母数が下限以上のときに行う
  判定の窓は Heartbeat の途絶の基準と同じ 30 秒とする。判定時刻の直前「基準＋窓」の間に Heartbeat を送ってきた、登録解除されていない観測ページ端末を母数とし、そのうち判定時刻に途絶している端末を途絶の数とする（ADR-0100）
  保留中でないときに保留の条件を満たしたら、保留を始める。保留の開始時刻は DB に全テナントで 1 つだけ持ち、`ListEdgeDevices` と観測サイクルの処理のたびに判定する
   保留するのは、保留の開始時刻の直前「基準＋窓」の間に最後の Heartbeat を送り、判定時刻に途絶している観測ページ端末である。保留の開始より前に窓の外で途絶えていた端末は保留しない
  保留には上限時間を置き、上限時間を超えても途絶が続く観測ページ端末は通常どおり切断する。保留中に Heartbeat が戻った観測ページ端末は、切断も観測不能化も起きなかったものとして扱う
  保留は、保留の開始から上限時間に達したとき、または母数が下限以上で途絶の割合が閾値未満になったときに終える。母数が下限未満になっただけでは終えない
  閾値、母数の下限、上限時間は本サービスの設定とし、既定値は閾値 0.8、母数の下限 10 台、上限時間 5 分とする
  保留の開始時刻、終了時刻、開始時の途絶の数を DB に履歴として残し、削除しない。判定にはテナントを跨いで数えた件数だけを使い、観測ページ端末の中身は読まない
  登録解除は `UnregisterEdgeDevice` による明示の操作であり、復帰しない（恒久的）。両者は `EdgeDevice.unregistered` で区別する
- Flow へ渡す観測の信頼度（`confidence_flag`）は、計測の途絶から本サービスが決める（Flow Control）
  グラフ要素に付いた観測点のうち、今の窓で計測した観測点が 1 つ以上あれば、それらの観測点だけで合成して OK とする。なければ、最後の計測から 15 分以内の観測点の最後の値で合成して HOLD とする。それもなければ INVALID とする（ADR-0134）
  カメラ方式の観測点で `mean_detected_people` のない計測（検知フレームが 0 のウィンドウ）は、その観測点が計測しなかったものとして扱う
  Heartbeat の途絶による切断で観測不能化した観測点も、計測の途絶と同じく扱う。観測点の設定（`enabled = false`）による観測不能化と、登録解除による観測不能化では、その観測点を直ちに合成から除く
  HOLD の間は、15 分以内の観測点の最後の値で合成し、占有量変化は欠測として渡す。HOLD の値は観測スナップショットに入れない
  HOLD と INVALID のグラフ要素は、観測スナップショットとスタッフ向けの詳細状況（`GetEventOverview`）で欠測とする。直近有効値は出さない
  `GetEventOverview` では、欠測のグラフ要素を省かず、値の欄（ルートの流量を含む）をすべて未設定にしたスコアとして返す。スナップショットの履歴には保存せず、Flow へ渡す履歴と統計から除く
- エッジ端末は種別を持つ。観測ページ端末は観測点を所有し、Heartbeat と `online` で稼働を判定する。カメラ端末は映像ソースで、観測点を所有せず、Heartbeat も `online` も持たない
  RegisterEdgeDevice は観測ページ端末でもカメラ端末でも観測点を登録せず、`ObservationPointRegistered` を発行しない（ADR-0138）
  観測ページ端末は観測点0個で登録する。観測点は、観測ページから AddObservationPoint で追加する（ADR-0137）
  AddObservationPoint は、名前が空なら `invalid_argument`、エッジ端末が存在しなければ `not_found`、カメラ端末または登録解除済みの端末なら `failed_precondition`、前後の空白を除いた名前が同じ観測点が同じ観測ページ端末にあれば `already_exists` を返す。`already_exists` により、追加の要求を再送しても観測点は重複しない
  カメラ端末は同一イベントの観測ページ端末1つに紐づける。カメラ端末は観測点に紐づかない。カメラ同士の紐づけは拒否する
  1つの観測ページ端末に複数のカメラ端末を紐づけられる。推論デバイスは1つの `edge_device_id` で複数のカメラを処理する（ADR-0130）
  ただし、1つの観測ページ端末に紐づくカメラ端末は、H.264 のカメラ端末1台か、JPEG または未申告のカメラ端末0台以上のどちらかに限る（ADR-0136）。数えるのは登録解除済みでないカメラ端末だけとする
  H.264 のカメラ端末が紐づく観測ページ端末へカメラ端末を RegisterEdgeDevice で登録する要求と、ほかのカメラ端末も紐づく観測ページ端末のカメラ端末に H.264 を申告する ReportCameraTransport は、`failed_precondition` を返す
  カメラ端末の登録解除では、BFF が先に IdP へ端末の失効を記録し、成功してから Observation の登録解除を確定する。Observation の登録解除後、BFF は接続委任も失効させる。IdP に失効を記録できなければ登録解除を完了させない
  RegisterEdgeDevice でカメラ端末を登録するときは、紐づけ先の観測ページ端末1つを指定する。観測ページ端末の登録では、カメラの紐づけ先を指定しない。指定した端末が存在しない場合は `not_found`、別イベントの場合は `permission_denied`、観測ページ端末でない場合は `invalid_argument`、登録解除済みの場合は `failed_precondition` を返す。種別と紐づけ先の組み合わせが不正な場合は `invalid_argument` を返す。`kind` を省略した要求は観測ページ端末として扱う
- カメラ端末の映像方式は、ファームウェアの申告を ReportCameraTransport で記録する（ADR-0136）
  管理 UI は、Web Serial で初期設定を書き込む前にファームウェアの状態を問い合わせ、応答に映像方式があれば ReportCameraTransport を呼ぶ。拒否されたら初期設定とデバイス認可の承認に進まない。応答に映像方式がなければ未申告のまま続ける
  RegisterEdgeDevice で登録した直後のカメラ端末は未申告とする。登録の要求では映像方式を受け取らない
  同じ値の再申告は成功とし、異なる値は上書きする。登録解除を伴わない機材交換で別の映像方式の機材に替えた場合も、新しい申告で上書きする
  対象が観測ページ端末、登録解除済みの端末の場合は `failed_precondition` を返す。`camera_transport` が UNSPECIFIED の要求は `invalid_argument` を返す
  観測ページは、紐づくカメラ端末の映像方式から観測方式を決める。カメラ端末がないとき、または H.264 のカメラ端末1台のときは連続観測、それ以外は ADR-0130 の直列処理でバースト観測とする。未申告は JPEG と同じに扱う
- 観測ページ端末の稼働状態は本サービスが Heartbeat から判定し、`ListEdgeDevices` の `EdgeDevice.online` と `last_heartbeat_at` で返す
  稼働中は、観測ページが WebRTC で待ち受けていることを表す（Edge Bridge Service）。観測ページは待ち受けている間だけ Heartbeat を送り、待ち受けをやめたら送らない
  カメラ端末は Heartbeat を送らないため、`online` と `last_heartbeat_at` は値を持たない
  カメラ端末に Heartbeat、ReportMeasurements、ListEdgeDeviceObservationPoints、AddObservationPoint を送ると `failed_precondition` を返す。カメラ端末は観測点を持たない
  `online` の判定は切断の判定と同じ基準を使う。基準は Heartbeat の途絶30秒とし、観測ページは基準より短い10秒間隔で送る。基準の時間は本サービスの設定であり、呼び出し側に判定を複製させない
  経路の障害の疑いで切断を保留している間も、`online` と `last_heartbeat_at` は Heartbeat の受信の事実どおりに返す。このため保留中は、`online` が false でも切断していない観測ページ端末がありうる
- 登録解除は論理削除であり、エッジ端末と配下観測点の識別子を保持する
  観測点を物理削除するとグラフ編集が持つ観測点とグラフ要素の対応の参照先が失われるため、識別子は残す
  観測ページ端末の配下観測点は観測不能化（`enabled = false`）し、観測再開の対象から外す
  カメラ端末は観測点を持たないため、観測不能化は行わない。BFF が IdP のデバイス認可と接続委任を失効させる
- 登録解除の取り消しは設けない。撤去した端末を再び使う場合は新規登録とし、グラフ紐づけをやり直す
  機材の入れ替えは登録解除を伴わない。新しい機材に同じ観測ページ URL を設定すれば同一のエッジ端末として続く
  カメラ端末を登録解除した後に同じ機材を再び使う場合も、新規登録として新しい `edge_device_id` を発行する。登録解除を伴わない機材交換では、新しい機材に同じ `edge_device_id` を書き込み、Device Authorization をやり直す
  ただし、計測の水準が変わる機材の入れ替え、ラインの増減、エリアの変更では、観測点を登録し直す運用とする。本サービスはライン設定もエリアも持たず、同じ観測点のままではこれらの変化を検知できないため
  あるエリアを変えても、同じ端末のほかの観測点の検知人数の水準は変わらない。登録し直すのは、エリアを変えた観測点だけとする
- 登録解除済みのエッジ端末の扱い: `ReportMeasurements`／`Heartbeat`／`ListEdgeDeviceObservationPoints`／`AddObservationPoint` は `failed_precondition` を返す
  発行済みの観測ページ URL は無効となり、開いても計測値を送れない
  `ListEdgeDevices` は既定で解除済みを返さず、`include_unregistered` の指定時のみ含める
  既に受信済みの計測値と観測スナップショットは削除しない
- ゲートの扱い: 設計時指定（Graph Authoring が所有し、GetGatePoints で供給）を基に、未開設のゲートは閉状態の GateState として Line へ渡す
  開閉とサービスレート設定値は本サービスの OperateGate（スタッフアプリが直接呼ぶ）で上書きする
- 検知状態（Flow 所有）と行列状態（Line 所有）は本サービスが解釈せず永続化し、次回要求で返送する
  行列状態は Operation への配信のため `tolo.operation.v1.QueueSummary` へ機械的に写すが、本サービスの判断には用いない
  ゲスト向けの行列数値は Line の案内ダイジェスト（`GuideQueuesResponse.guest_digest`）をそのまま `QueueStatus` へ写して publish し、QueueState の中身には依存しない
- エッジ端末の認証・認可は IdP 発行トークン（`event_access`）による。観測ページはブラウザで動くが、BFF の背後の confidential client であり、OIDC の認証、Token Exchange、トークンの更新は BFF が行う
- 観測ページは BFF を経由して Service Gateway を呼ぶ。外部トークンはブラウザへ渡さない（ADR-0087）
- カメラ端末は Device Authorization Grant で `event_access` を得る。主体は承認したスタッフ、scope は `events.stream`、クレームに `edge_device_id` を持つ。カメラは BFF を挟まず Edge Bridge Service を呼ぶ（ADR-0127、ADR-0128）
- 観測ページ端末からの計測は、観測ページの発行 URL に含まれる `edge_device_id` で示す
  RegisterEdgeDevice 応答で観測ページ端末ごとの固定 URL のパスを返す。管理 UI がテナントのサブドメイン名のホストを付けて固定 URL とし（ADR-0104）、現場ではこれをキオスクの起動 URL やブックマークに設定する
  観測ページ端末のブラウザは識別子を保持しない。ブラウザデータの消去・ITP によるストレージ削除・キオスクのクリーン起動で識別子を失わないための規約である
  機材を入れ替える場合は、新しい機材に同じ URL を設定すれば同一の観測ページ端末として続く
  URL は秘密ではない。提示しても権限は生じず、計測値の送信には別途 `event_access` を要する
  カメラ端末は観測ページ URL を持たない。初期設定で書き込んだ `edge_device_id` を不揮発領域に保持し、signaling のパスに使う。これは ADR-0038 の例外である（ADR-0126）
- `edge_device_id` は URL に載るため、テナント・イベントと同じく公開 ID（ランダムな 16 文字 hex）とし、内部主キーを外へ出さない
- 観測サイクル（スナップショット確定 → Flow／Line への要求）は計測値の到着を契機に実行する（ADR-0092、ADR-0142）
  `ReportMeasurements` は計測値を受理して永続化した後、サイクルを待たずに応答する。成功応答は永続化を表し、観測サイクルの完了も成否も表さない
  サイクルは応答の後に同じプロセスで非同期に回し、要求の取り消しから切り離して進める。常駐のタイマーでは回さないため、後段の呼び出しには、計測値を送ってきた要求が運んだ入口内部 JWT を文脈トークンとして使う
  同じイベントのサイクルは同時に 1 つだけ回し、次のサイクルは直前のサイクルの開始から 30 秒（観測ページの報告間隔）以上たってから始める
  サイクルの実行中、または直前の開始から 30 秒以内に届いた計測報告では新しいサイクルを起動せず、それらの報告を後続のサイクル 1 回にまとめる。後続のサイクルは直前の開始から 30 秒後と実行中のサイクルの終了のうち遅い方の時点で始め、まとめた報告のうち最後に届いた報告の入口内部 JWT を文脈トークンとして使う。タイマーは後続のサイクルを待つ間だけ置く
  直列化と開始の間隔はプロセスごとに保つ。最適化の結果（検知状態を含む）は、サイクルが読んだ前回の結果が保存の時点でも最新である場合に限って保存する。保存できなかったサイクルは結果を捨て、Operation へ配信せず、ログに残す
  プロセスの終了などで実行されなかったサイクルは回し直さない。後続のサイクルを待つ間にプロセスが終わった場合も同じとする。次の計測報告のサイクルが永続化済みの計測値を含めて処理する
  最後の後段呼び出しは、入口内部 JWT の実際の `exp` より前に開始する。入口変換の `exp` は元トークンの残存時間で120秒より短くなる場合があるため、固定の TTL とは比較しない。厳密モードの求解にも、この開始期限へ収まる時間予算を与える
  期限までに次の後段呼び出しを開始できないサイクルは、その時点で打ち切り、残りの呼び出しを行わない。開始済みの呼び出しは各 RPC の timeout に従って完了させる。打ち切ったサイクルの数を記録する
  `time_to_last_downstream_start_seconds` は入口から最後の後段呼び出しの開始までを計測し、入口 JWT の `exp` までの実時間予算と比較する。後続のサイクルでは、まとめた報告のうち最後に届いた報告の受信を入口とする。次の `cycle_end_to_end_duration_seconds` も同じとする
  `cycle_end_to_end_duration_seconds` は入口から後段呼び出しの完了までを計測し、30秒の配信 SLO と各 RPC の timeout に対する性能指標とする。JWT の TTL または `exp` をサイクル完了期限として扱わない（spec-base/nonfunctional.md）
- 観測ページ端末由来（source=EDGE）の計測値は、テナント、`event_id`、`edge_device_id`、`observation_point_id`、`window_start` の組を一意とする（ADR-0090）。テナントは `event_access` から取る
  すでに受理した組の計測値を再び受けたときは、保存し直さず、二重に計上しない。先に受理した値を正とし、後から届いた値で上書きしない。値が異なる場合は記録を残す
  重複を含む要求も、要求全体としては成功とする。`accepted_count` はその要求で新たに受理した計測値の数とする。新たに受理した計測値が 1 件もない要求は、観測サイクルを起動しない
  観測ページは、送信に失敗したウィンドウの計測値を保持し、`window_start` と `window_end` を変えずに次の送信に含めて再送する。保持する量には上限を置き、上限を超えたら古いウィンドウから捨てる。上限の値は実装フェーズで確定する
  経路の停止から復旧した後にまとめて届く古いウィンドウの計測値を、観測スナップショットにどう反映するかは実装フェーズで確定する
  QR 由来（source=QR）の計測値は対象外とする
- QR 由来計測（source=QR）は設置箇所単位で計上する（QR は設置箇所×種類ごとの発行 URL。計上は設置箇所単位）
  設置箇所は `Measurement.qr_location_id` で指定する。所有はグラフ編集の QrLocation（グラフ要素参照付き）
  ゲスト用ページを開くたびに、その設置箇所で 1 人の人数増加として数える。QR は向きを持たないため、計上は `count_in` に入れ、`count_out` は 0 とする
- QR 設置箇所は QR 方式の観測点として扱う。カメラ方式の観測点と対等であり、補完的な位置づけではない
  登録はグラフ編集の `AddQrLocation` が所有し、本サービスは `GetQrLocations` で取得して観測点として読み替える。観測点として別途登録しない
  QR 方式の観測点はエッジ端末に属さない。Heartbeat を持たないため観測不能化の対象外とし、計上がゼロでも障害と判定しない
- 一つのグラフ要素に紐づく観測点は、カメラ方式か QR 方式のどちらかに揃える。併存させない
  併存すると同一の来場者をカメラと QR で二重に数えるため。この制約はグラフ編集が紐づけ時に検証する
- 観測スコアには計測方式に応じた悉皆性を付す。QR 方式は自発的な読み取りに依存し採取率が未知のため、悉皆計測ではない
  悉皆でないスコアは容量ヒントとの比較およびポイント間の大小比較に使えない。時系列比較（履歴パーセンタイルによる高停滞判定）にのみ用いる
- QR 方式の観測点の計上は、QrLocation の GraphAnchor でグラフ要素へ写し、窓の中に終わる計測の `count_in` の合計を窓の長さ（分）で割ってスコアにする
  ルートに置いた QR は流量スコアのスカラー値（`RouteScore.scalar_flow`。人/分）、ポイントに置いた QR は占有量変化（`PointScore.occupancy_delta`。人/分）とする。人数スコアは欠測とし、`people_score` を未設定にする
  Guest Service がまとめて送るため、一つの窓に複数の計測が入りうる。カメラ方式のように最新の 1 件だけを使わない
- 悉皆でないスコアは Flow へ渡さない。Flow の型は悉皆性の欄を持たず、受け取ったスコアを絶対量として比較するため
  QR 方式は停滞量スコアを作らないため、Flow が悉皆でないスコアに許される時系列比較に使える値はない。Flow に悉皆性の欄を足すのは、悉皆でないスコアを Flow で使う必要が生じたときとする
