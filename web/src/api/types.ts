export const SCOPES = [
  "gm:read",
  "gm:write",
  "ops:pvf",
  "ops:channel",
  "ops:launcher",
  "bot:manage",
  "audit:manage",
] as const;
export type Scope = (typeof SCOPES)[number];

export type Timestamp = string | number;

export interface PublicStatus {
  name: string;
  version: string;
  needs_setup: boolean;
  restart_mode?: string;
}

export interface SetupBeginRequest {
  username: string;
  password: string;
}
export interface SetupBeginResponse {
  setup_token: string;
  totp_secret: string;
  otpauth_uri: string;
}
export interface SetupVerifyRequest {
  setup_token: string;
  totp_code: string;
}
export interface LoginRequest {
  username: string;
  password: string;
  totp_code: string;
}

export interface Actor {
  type: string;
  name: string;
  scopes: string[];
}

export interface CliAuthRequestInfo {
  user_code: string;
  device_name: string;
  requested_scopes: string[];
  status: string;
  ip?: string;
  created_at?: Timestamp;
  expires_at?: Timestamp;
}
export interface CliAuthDecision {
  user_code: string;
  approve: boolean;
  token_name?: string;
  scopes?: string[];
  expires_in_days?: number;
  totp_code?: string;
}

export interface ApiToken {
  id: string;
  name: string;
  kind: "cli" | "api";
  device_name?: string;
  scopes: string[];
  created_at?: Timestamp;
  expires_at?: Timestamp;
  last_used_at?: Timestamp;
  revoked_at?: Timestamp;
}
export interface CreateTokenRequest {
  name: string;
  scopes: string[];
  expires_in_days?: number;
  totp_code: string;
}
export interface CreatedToken {
  token: string;
}

export interface RsaStatus {
  configured: boolean;
  fingerprint: string;
  public_key_pem?: string;
  bits?: number;
  updated_at?: Timestamp;
}
export type RsaUpdateRequest =
  | { regenerate: true }
  | { private_key_pem: string; public_key_pem?: string };

export interface PvfVersion {
  id: string;
  filename: string;
  sha256: string;
  size: number;
  note: string;
  is_live: boolean;
  created_at?: Timestamp;
}
export interface PvfVersionList {
  versions: PvfVersion[];
  live_sha256: string;
}
export interface DeployRequest {
  restart_channel?: boolean;
  dry_run?: boolean;
}
export interface RollbackRequest {
  restart_channel?: boolean;
}
export interface DryRunPreview {
  dry_run: true;
  action: string;
  affected_count: number;
  warnings: string[];
  preview?: Record<string, unknown>;
}

export const PVF_PROTECTION_MODES = ["none", "verify", "encrypt"] as const;
export type PvfProtectionMode = (typeof PVF_PROTECTION_MODES)[number];
export interface PvfProtection {
  mode: PvfProtectionMode;
  has_key: boolean;
  key_fingerprint: string;
  live_plain_sha256: string;
  live_encrypted_sha256: string;
  live_size_bytes?: number;
}

export interface ChannelStatus {
  container: {
    name: string;
    id?: string;
    image?: string;
    state: string;
    status_text?: string;
    health?: string;
    started_at?: Timestamp;
    error?: string;
  };
  database: {
    connected?: boolean;
    topology?: string;
    latency_ms?: number;
    error?: string;
  };
  restart_mode?: string;
  pvf_deployed_at?: Timestamp;
  channel_restarted_at?: Timestamp;
  restart_needed?: boolean;
}

export interface LogLine {
  text: string;
  stream?: string;
}

export const ASSIST_KEYS = [
  "enabled",
  "allow_hotkeys",
  "skip_room",
  "auto_pickup",
  "open_warehouse",
  "repair_all",
  "repair_equipped",
  "disassemble",
  "sell",
  "epic_no_confirm",
  "sss_rating",
] as const;
export type AssistKey = (typeof ASSIST_KEYS)[number];
export type AssistDefaults = Record<AssistKey, boolean>;

export interface LauncherConfig {
  server_name: string;
  gateway_url: string;
  game_host: string;
  announcement: string;
  hot_update_enabled: boolean;
  include_assist: boolean;
  include_publickey?: boolean;
  launcher_exe_name?: string;
  pvf_protection?: PvfProtectionMode;
  assist_defaults: AssistDefaults;
  last_built_at?: Timestamp;
  rebuild_recommended?: boolean;
  rebuild_reasons?: string[];
}
export type LauncherArch = "amd64" | "arm64";
export interface LauncherBuildRequest extends LauncherConfig {
  arch: LauncherArch;
}

export interface AuditLog {
  id: string;
  created_at?: Timestamp;
  actor_type: string;
  actor_name: string;
  module: string;
  action: string;
  target: string;
  params?: unknown;
  ok: boolean;
  result: string;
  error?: string;
}
export interface AuditQuery {
  page?: number;
  page_size?: number;
  module?: string;
  target?: string;
  q?: string;
}
export interface AuditPage {
  items: AuditLog[];
  page: number;
  page_size: number;
  total: number;
}

export interface UploadProgress {
  loaded: number;
  total: number;
}

export interface DownloadedFile {
  blob: Blob;
  filename: string;
}

export interface GmPage<T> {
  items: T[];
  page: number;
  page_size: number;
  total: number;
}

export type ItemCategory = "equipment" | "stackable" | "avatar" | "creature" | "creature_equip";
export interface GmItem {
  item_id: number;
  name: string;
  category: string;
  sub_category?: string;
  rarity?: number;
  level?: number;
  pvf_path?: string;
}
export interface ItemQuery {
  q?: string;
  category?: ItemCategory;
  page?: number;
  page_size?: number;
}
export interface ItemIndexStatus {
  state: "idle" | "running" | "done" | "failed";
  progress: number | null;
  phase?: string;
  processed?: number;
  total?: number;
  added?: number;
  updated?: number;
  removed?: number;
  skipped: boolean;
  pvf_sha256?: string;
  categories: { name: string; count: number }[];
  started_at?: Timestamp;
  finished_at?: Timestamp;
  error?: string;
}

export type AccountMode = "account" | "uid" | "char" | "online";
export type CharacterMode = "char" | "uid" | "account" | "online";
export interface GmQuery<M extends string> {
  mode: M;
  q?: string;
  exclude_bots: boolean;
  page?: number;
  page_size?: number;
}

export interface GmAccount {
  uid: number;
  name: string;
  ip?: string;
  online?: boolean;
  channel?: string;
  is_bot: boolean;
  banned: boolean;
  ban_reason?: string;
  ban_until?: Timestamp;
  ban_permanent?: boolean;
  cera?: number;
  cera_point?: number;
  character_count?: number;
  qq?: string;
  created_at?: Timestamp;
  last_login_at?: Timestamp;
}
export interface GmAccountDetail extends GmAccount {
  characters: GmCharacter[];
}
export interface GmCharacter {
  cid: number;
  uid: number;
  account: string;
  name: string;
  level?: number;
  job?: number;
  grow_type?: number;
  job_name?: string;
  pvp_grade?: number;
  online?: boolean;
  channel?: string;
  is_bot: boolean;
}

export type BanRequest =
  | { banned: false }
  | { banned: true; reason: string; permanent: true }
  | { banned: true; reason: string; permanent: false; duration_days: number };

export type CharacterAction =
  | { action: "rename"; params: { name: string } }
  | { action: "change-job"; params: { job: number; grow_type: number } }
  | { action: "set-level" | "set-pvp-level"; params: { level: number } }
  | {
      action:
        | "clear-inventory"
        | "clear-avatar"
        | "clear-creature"
        | "infinite-weight"
        | "unlock-slots"
        | "max-subjob";
      params?: undefined;
    };

export interface CeraRatio {
  cera_per_unit: number;
  cera_point_per_unit: number;
}
export interface CeraRechargeRequest {
  uid: number;
  cera: number;
  cera_point: number;
}
export interface CeraBalance {
  cera?: number;
  cera_point?: number;
}
export interface OnlineRewardConfig {
  enabled: boolean;
  interval_minutes: number;
  cera: number;
  cera_point: number;
  exclude_bots: boolean;
}
export interface OnlineRewardRun {
  ran_at?: Timestamp;
  online_accounts: number;
  awarded: number;
  failed: number;
  cera: number;
  cera_point: number;
  error?: string;
}
export interface OnlineRewardStatus {
  config: OnlineRewardConfig;
  running: boolean;
  next_run_at?: Timestamp;
  last_run?: OnlineRewardRun | null;
  total_runs: number;
  total_awards: number;
  total_cera: number;
  total_cera_point: number;
}

export type AttachmentKind = "basic" | "avatar" | "creature" | "creature_equip" | "gold_only";
export interface MailAttachment {
  kind: AttachmentKind;
  item_id: number;
  count?: number;
  upgrade?: number;
  amplify_option?: number;
  amplify_value?: number;
  seperate_upgrade?: number;
  grade?: number;
  enchant_card_id?: number;
  seal_flag?: boolean;
  gold?: number;
}
export interface MailContent {
  title: string;
  body: string;
  attachments: MailAttachment[];
}
export type MailTargetMode = "selected" | "online" | "all";
export interface BatchMailRequest extends MailContent {
  target_mode: MailTargetMode;
  charac_nos?: number[];
  exclude_bots: boolean;
}
export interface BatchMailPreview {
  players: number;
  mails: number;
  warnings: string[];
}
export interface BatchMailResult {
  sent?: number;
  failed?: number;
  failures: { cid: number; name: string; error: string }[];
}

export type MailFilter = "all" | "read" | "unread";
export interface MailQuery {
  filter: MailFilter;
  charac_no?: number;
  page?: number;
  page_size?: number;
}
export interface GmMail {
  id: string;
  cid: number;
  character: string;
  sender?: string;
  title?: string;
  item_id?: number;
  item_name?: string;
  item_rarity?: number;
  count?: number;
  upgrade?: number;
  amplify_option?: number;
  amplify_value?: number;
  seperate_upgrade?: number;
  seal_flag?: boolean;
  gold?: number;
  read?: boolean;
  sent_at?: Timestamp;
  received_at?: Timestamp;
}

export interface GameEventRequest {
  event_type: number;
  parameter1: number;
  parameter2: number;
  server_id: number;
  expl: string;
}
export interface EventPreset extends Omit<GameEventRequest, "server_id"> {
  id: string;
  name: string;
  server_id?: number;
}
export interface GameEvent extends GameEventRequest {
  log_id: number;
  name?: string;
  active: boolean;
  started_at?: Timestamp;
  ends_at?: Timestamp;
}

export const BAG_CONTAINERS = [
  "equip",
  "inventory",
  "creature_equip",
  "cargo",
  "account_cargo",
  "creatures",
  "avatars",
] as const;
export type BagContainer = (typeof BAG_CONTAINERS)[number];

export interface BagSlotItem {
  slot: number;
  ui_id?: number;
  item_id: number;
  item_name?: string;
  item_rarity?: number;
  item_type?: number;
  count: number;
  upgrade?: number;
  amplify_option?: number;
  amplify_value?: number;
  seperate_upgrade?: number;
  endurance?: number;
  enchant_card_id?: number;
  seal_flag?: boolean;
  raw_hex?: string;
}
export interface BagContents {
  items: BagSlotItem[];
  capacity?: number;
}
export interface BagUpdateRequest {
  items: BagSlotItem[];
  force_online: boolean;
}
export interface BagImportRequest {
  bundle: Record<string, unknown>;
  dry_run: boolean;
  force_online: boolean;
}
export interface BagImportPreview extends DryRunPreview {
  errors: string[];
}

export type CdkMode = "single_use" | "shared";
export interface CdkReward {
  mail_title: string;
  mail_body: string;
  gold: number;
  cera: number;
  cera_point: number;
  items: MailAttachment[];
}
export interface CdkBatch {
  id: number;
  name: string;
  description?: string;
  code_mode: CdkMode;
  reward: CdkReward;
  max_uses_per_account: number;
  total_uses_limit: number;
  used: number;
  total?: number;
  enabled: boolean;
  expires_at?: Timestamp;
  created_at?: Timestamp;
}
export interface CdkBatchCreateRequest {
  name: string;
  description?: string;
  code_mode: CdkMode;
  reward: CdkReward;
  max_uses_per_account?: number;
  total_uses_limit?: number;
  expires_at?: string | null;
  count?: number;
  prefix?: string;
  custom_code?: string;
}
export interface CdkBatchPatch {
  name?: string;
  description?: string;
  enabled?: boolean;
  expires_at?: string | null;
}
export interface CdkGenerateRequest {
  count: number;
  prefix?: string;
}
export type CdkCodeStatus = "active" | "used" | "revoked";
export interface CdkCode {
  code: string;
  status: CdkCodeStatus;
  used_count?: number;
  created_at?: Timestamp;
}
export interface CdkCodeQuery {
  status: CdkCodeStatus | "all";
  q?: string;
  page?: number;
  page_size?: number;
}
export interface CdkRedemptionQuery {
  batch_id?: number;
  code?: string;
  uid?: number;
  page?: number;
  page_size?: number;
}
export interface CdkRedemption {
  id: string;
  created_at?: Timestamp;
  code: string;
  batch_id?: number;
  batch_name?: string;
  uid?: number;
  account?: string;
  cid?: number;
  character?: string;
  status: string;
  error?: string;
}

export interface GatewayPlayer {
  uid?: number;
  username: string;
  characters: GmCharacter[];
}
export interface GatewayRedeemRequest {
  username: string;
  password: string;
  charac_no?: number;
  code: string;
}
export interface GatewayRedeemResult {
  batch_name?: string;
  item_count: number;
  gold: number;
  cera: number;
  cera_point: number;
}

export interface BotZone {
  name: string;
  village: number;
  area: number;
  x_min: number;
  x_max: number;
  y_min: number;
  y_max: number;
}
export interface BotConfig {
  enabled: boolean;
  auto_online_on_restart: boolean;
  auto_online_count: number;
  channel_host: string;
  channel_port: number;
  ramp_per_sec: number;
  zones: BotZone[];
  walk_enabled: boolean;
  walk_interval_min_sec: number;
  walk_interval_max_sec: number;
  chat_enabled: boolean;
  chat_interval_min_sec: number;
  chat_interval_max_sec: number;
  phrases: string[];
}

export interface BotOutfit {
  equipment: number[];
  avatars: number[];
  pet: number;
}
export interface BotPosition {
  village: number;
  area: number;
  x: number;
  y: number;
}
export type BotState = "STOP" | "INIT" | "LOGIN" | "RUN" | "CLEAN" | "WRONG";

export interface BotEntry {
  uid: number;
  charac_no: number;
  account_name: string;
  charac_name: string;
  group: string;
  charac_slot: number;
  enabled: boolean;
  outfit: BotOutfit;
  state: BotState;
  stopping: boolean;
  last_error?: string;
  attempts: number;
  retry_at?: Timestamp;
  online_since?: Timestamp;
  position?: BotPosition;
}
export type BotEntryPatch = Pick<BotEntry, "uid"> &
  Partial<Pick<BotEntry, "charac_no" | "group" | "charac_slot" | "enabled" | "outfit">>;

export interface BotChannelStatus {
  host: string;
  port: number;
  reachable: boolean;
  error?: string;
  checked_at?: Timestamp;
}
export interface BotStatus {
  enabled: boolean;
  online: number;
  total: number;
  groups: string[];
  recovering_since?: Timestamp;
  channel: BotChannelStatus;
  config: BotConfig;
  bots: BotEntry[];
}
export interface BotStartRequest {
  count?: number;
  group?: string;
}
export interface BotStopRequest {
  all?: true;
  count?: number;
  group?: string;
}
export interface BotSayResult {
  sent: number;
  failed: number;
}
