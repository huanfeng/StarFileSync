import type { EndpointKind } from '../api'

/** 存储位置类型的界面名称 */
export const kindLabels: Record<EndpointKind, string> = {
  local: '本机',
  smb: 'SMB',
  sftp: 'SFTP',
  webdav: 'WebDAV',
  s3: 'S3',
}
