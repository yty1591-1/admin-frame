import type { PageQuery } from '../configcenter/types';

/** 设备注册状态。停用只影响隧道登录与令牌签发，记录与公钥保留。 */
export type RobotDeviceStatus = 'active' | 'disabled';

/** 验签公钥版本状态。 */
export type RobotKeySetStatus =
  /** 已生效。首版预置直接落到这里；轮换版本要等设备回执后才转入。 */
  | 'active'
  /** 已预置，等待设备 auth.keys 回执（只有轮换版本会停在这一步）。 */
  | 'provisioning'
  /** 已被新版本取代。 */
  | 'retired'
  /** 已全量吊销。 */
  | 'revoked';

/** 吊销 / 踢线指令向隧道进程的下发结果。 */
export type RobotTunnelDispatch =
  | 'failed'
  | 'offline'
  | 'sent'
  | 'unconfigured';

export interface RobotDevice {
  certificate_fingerprint: string;
  created_at: string;
  profile: string;
  robot_id: string;
  status: RobotDeviceStatus;
  tenant_id: string;
  updated_at: string;
}

/** 启停响应；停用时附带 tunnel_disconnect。 */
export interface RobotDeviceStatusResult extends RobotDevice {
  tunnel_disconnect?: RobotTunnelDispatch;
}

/** 型号目录条目（发号用）。 */
export interface RobotDeviceModel {
  default_profile: string;
  model_code: string;
  name: string;
  status: 'active' | 'retired';
}

export interface RobotDeviceModelListData {
  items: RobotDeviceModel[];
}

/** 一次性安装链接签发结果；install_url / stage0_command 仅此响应出现明文 token。 */
export interface RobotInstallLink {
  expires_at: string;
  install_url: string;
  robot_id: string;
  /** 服务端组装的 Stage-0 一键命令；未配置制品基址时为空。 */
  stage0_available?: boolean;
  stage0_command?: string;
}

/** 设备安装引导聚合状态（不含 token）。 */
export interface RobotInstallStatus {
  certificate_bound: boolean;
  detail?: string;
  has_link: boolean;
  has_progress: boolean;
  link_expires_at?: string;
  link_redeemed: boolean;
  reported_at?: string;
  robot_id: string;
  stage?: string;
  status?: 'failed' | 'started' | 'succeeded';
}

export interface RobotDeviceListData {
  items: RobotDevice[];
  page: number;
  page_size: number;
  total: number;
}

export interface RobotDeviceListParams extends PageQuery {
  keyword?: string;
  model_code?: string;
  status?: RobotDeviceStatus;
  tenant_id?: string;
}

/**
 * 发号 / 过渡登记请求。
 * 目标态：`model_code`（+ 可选 tenant_id）；指纹改走 install redeem。
 */
export interface RobotDeviceRegisterPayload {
  certificate_fingerprint?: string;
  model_code?: string;
  profile?: string;
  robot_id?: string;
  tenant_id?: string;
}

export interface RobotKeySetVersion {
  created_at: string;
  robot_id: string;
  status: RobotKeySetStatus;
  version: string;
}

export interface RobotKeySetVersionListData {
  items: RobotKeySetVersion[];
  total: number;
}

export interface RobotKeySetStagePayload {
  /** RFC 7517 JWKS 文本；后端只接受公钥成员。 */
  jwks: string;
  version: string;
}

export interface RobotKeySetRevokeResult {
  robot_id: string;
  status: 'revoked';
  tunnel_dispatch: RobotTunnelDispatch;
}

export interface RobotDeviceVersion {
  /** 能否解析 ros_distro；只表示可解析性，不参与鉴权判定。 */
  distro_known?: boolean;
  firmware_known: boolean;
  firmware_version: string;
  /** 契约偏差清单；空数组表示无偏差。 */
  issues: string[];
  observed_at: string;
  profile_known: boolean;
  robot_id: string;
  /** ROS 发行版；未编译 ROS 后端时缺省。 */
  ros_distro?: string;
  ros_profile: string;
}

export interface RobotDeviceVersionListData {
  items: RobotDeviceVersion[];
  page: number;
  page_size: number;
  total: number;
}

export interface RobotDeviceVersionListParams extends PageQuery {
  firmware_version?: string;
  ros_profile?: string;
}

export interface RobotDeviceVersionBucket {
  count: number;
  firmware_known: boolean;
  firmware_version: string;
  ros_profile: string;
}

export interface RobotDeviceVersionSummaryData {
  items: RobotDeviceVersionBucket[];
  total: number;
}

export type RobotControlAvailability =
  | 'disabled'
  | 'keys_not_ready'
  | 'offline'
  | 'ready'
  | 'route_unavailable';

export interface RobotControlSession {
  availability: RobotControlAvailability;
  capability_revision?: string;
  connected: boolean;
  device_status: RobotDeviceStatus;
  firmware_known: boolean;
  firmware_version?: string;
  granted_scopes: string[];
  keys_ready: boolean;
  keyset_version?: string;
  profile: string;
  profile_known: boolean;
  read_topics: string[];
  robot_id: string;
  routable: boolean;
  ros_distro?: string;
  ros_profile?: string;
  tenant_id: string;
  updated_at?: string;
}

export interface RobotTelemetrySample {
  msg: Record<string, unknown>;
  received_age_ms: number;
  received_at: string;
  topic: string;
}

export interface RobotControlTelemetry {
  robot_id: string;
  samples: RobotTelemetrySample[];
}

/** 封闭动作目录项（GET control/actions）。 */
export interface RobotControlActionCatalogItem {
  action: string;
  available: boolean;
  danger_level: 'high' | 'low' | 'medium';
  kind: string;
  motion_restricted: boolean;
  scope: string;
  unavailable_reason?: string;
}

export interface RobotControlActionCatalogData {
  items: RobotControlActionCatalogItem[];
  robot_id: string;
}

export interface RobotControlActionPayload {
  action: string;
  reason: string;
}

export interface RobotControlActionResult {
  accepted: true;
  action: string;
  executed_at: string;
  robot_id: string;
}
