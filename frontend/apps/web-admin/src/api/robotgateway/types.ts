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

/** 吊销指令向隧道进程的下发结果，与后端 tunnel_dispatch 一致。 */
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

export interface RobotDeviceListData {
  items: RobotDevice[];
  page: number;
  page_size: number;
  total: number;
}

export interface RobotDeviceListParams extends PageQuery {
  keyword?: string;
  status?: RobotDeviceStatus;
  tenant_id?: string;
}

export interface RobotDeviceRegisterPayload {
  certificate_fingerprint: string;
  profile: string;
  robot_id: string;
  tenant_id: string;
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
