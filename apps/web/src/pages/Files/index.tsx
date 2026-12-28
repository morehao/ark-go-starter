import { useState } from 'react'
import {
  App,
  Button,
  Descriptions,
  Input,
  Popconfirm,
  Space,
  Tooltip,
  Upload,
  type UploadProps,
} from 'antd'
import { PageContainer, tokens } from '@ark-go-starter/ui'
import {
  deleteFile,
  getFileDetail,
  serveFileURL,
  uploadFile,
} from '@ark-go-starter/api'
import type { FileDetail } from '@ark-go-starter/types'
import { localizeError } from '../../utils/errorMessage'
import {
  MULTIPART_THRESHOLD_BYTES,
  uploadMultipartFile,
  type MultipartProgress,
} from './multipart'
import AccessMethods from './AccessMethods'
import PartsDebug from './PartsDebug'

/**
 * 计算小文件的 SHA-256（小写 hex），仅供普通上传路径使用。
 *
 * golib v1.43.7 起 content_hash 是可选预期值：服务端会读取并校验实际内容、自行计算权威
 * SHA-256 / size / MIME；提交真实摘要会作为预期值在服务端比对（不一致拒绝，409）。
 * 这里仍计算并提交，用于演示「可选预期值校验」；不传也可以正常上传。
 *
 * 限制：crypto.subtle.digest 需要一次性读入整个文件，内存占用与文件同量级；
 * 因此超过 {@link MULTIPART_THRESHOLD_BYTES} 的文件走分片上传（见 ./multipart.ts，
 * 摘要用 js-sha256 增量计算，堆占用只与分块大小相关）。
 */
async function sha256Hex(file: File): Promise<string> {
  if (!globalThis.crypto?.subtle) {
    throw new Error('当前环境不支持 Web Crypto，无法计算文件 sha256（需 https 或 localhost 访问）')
  }
  const digest = await crypto.subtle.digest('SHA-256', await file.arrayBuffer())
  return Array.from(new Uint8Array(digest), (b) => b.toString(16).padStart(2, '0')).join('')
}

/** 字节数格式化为 B/KB/MB（保留两位小数，去掉多余尾零） */
function formatSize(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes < 0) return '-'
  if (bytes < 1024) return `${bytes} B`
  const units = ['KB', 'MB', 'GB', 'TB']
  let value = bytes / 1024
  let unitIndex = 0
  while (value >= 1024 && unitIndex < units.length - 1) {
    value /= 1024
    unitIndex += 1
  }
  const rounded = Math.round(value * 100) / 100
  return `${rounded} ${units[unitIndex]}`
}

/** 等宽字体样式（ID / URL / hash 专用，见 DESIGN.md §3） */
const monoStyle = { fontFamily: 'ui-monospace, monospace' as const }

/** 详情区字段的通用标签列样式 */
const labelStyle = { width: 120, color: tokens.textSecondary }

export default function FilesPage() {
  const { message } = App.useApp()
  // 当前展示的文件完整详情（上传成功后自动填充；也可通过「按文件 ID 查询」单独拉取）
  const [detail, setDetail] = useState<FileDetail | null>(null)
  // 上传中状态（禁用拖拽区）
  const [uploading, setUploading] = useState(false)
  // 分片上传进度文案
  const [progressText, setProgressText] = useState<string | null>(null)
  // 「按文件 ID 查询」输入框内容
  const [queryId, setQueryId] = useState('')
  // 详情查询中状态
  const [detailLoading, setDetailLoading] = useState(false)
  // 最近一次分片上传任务 ID（供「上传任务调试」默认带入）
  const [lastUploadId, setLastUploadId] = useState<string>('')

  /** 拉取并填充详情区（供上传成功、刷新、按 ID 查询复用） */
  const loadDetail = async (fileId: string, silent = false) => {
    setDetailLoading(true)
    try {
      const data = await getFileDetail(fileId)
      setDetail(data)
      return data
    } catch (e) {
      if (!silent) message.error(localizeError(e, '文件不存在或已删除'))
      return null
    } finally {
      setDetailLoading(false)
    }
  }

  /** 分片进度 → 中文文案（摘要与分片两个阶段分别描述） */
  const handleMultipartProgress = (progress: MultipartProgress) => {
    if (progress.phase === 'hashing') {
      setProgressText(`正在计算文件摘要… ${progress.percent}%`)
      return
    }
    setProgressText(`分片上传中 ${progress.partsDone}/${progress.partsTotal}（${progress.percent}%）`)
  }

  // customRequest：接管 antd Upload 的上传流程。
  // - 小文件（≤ 8 MiB）：先算摘要 → 普通上传（服务端流式落盘）；
  // - 大文件（> 8 MiB）：走 /uploads 上传任务（multipart），摘要增量计算、分片逐片直传，
  //   避免 crypto.subtle 把整个文件读进内存（见 ./multipart.ts）。
  //
  // golib v1.43.7 起全局去重在服务端登记 Blob 时完成：普通上传与上传任务 complete 都会
  // 按内容哈希复用已有 Blob、并各自新建一条逻辑 File（新 file_id）；CreateUpload 不再因
  // 内容已存在返回 409，因此无需「秒传探测 / 409 回退普通上传」分支。
  const customRequest: UploadProps['customRequest'] = async (options) => {
    const file = options.file as File
    setUploading(true)
    setProgressText(null)
    try {
      let uploadedRecord: FileDetail
      if (file.size > MULTIPART_THRESHOLD_BYTES) {
        const result = await uploadMultipartFile(file, handleMultipartProgress)
        uploadedRecord = result.file
        setLastUploadId(result.uploadId)
        message.success(`上传成功（分片上传 ${result.partsTotal} 片）`)
      } else {
        const hash = await sha256Hex(file)
        uploadedRecord = await uploadFile(file, hash)
        setLastUploadId('')
        message.success('上传成功')
      }
      // 上传成功后自动拉取完整详情填充详情区（详情失败时用上传返回的窄记录兜底回调）
      const full = await loadDetail(uploadedRecord.file_id, true)
      options.onSuccess?.(full ?? uploadedRecord, undefined as never)
    } catch (e) {
      message.error(localizeError(e, '上传失败，请检查后端是否可用'))
      options.onError?.(e instanceof Error ? e : new Error('上传失败'))
    } finally {
      setUploading(false)
      setProgressText(null)
    }
  }

  // 下载：用隐藏 <a download> 指向 serve 直出端点（e2e 依赖 download.url() 含 /serve）
  const handleDownload = () => {
    if (!detail) return
    const link = document.createElement('a')
    link.href = serveFileURL(detail.file_id)
    link.download = detail.name || detail.file_id
    link.rel = 'noopener'
    document.body.appendChild(link)
    link.click()
    document.body.removeChild(link)
  }

  const handleDelete = async () => {
    if (!detail) return
    try {
      await deleteFile(detail.file_id)
      message.success('删除成功')
      setDetail(null)
    } catch (e) {
      message.error(localizeError(e, '删除失败'))
    }
  }

  /** 刷新详情：重新按当前 id 拉取 */
  const handleRefresh = async () => {
    if (!detail) return
    const fresh = await loadDetail(detail.file_id)
    if (fresh) message.success('详情已刷新')
  }

  /** 按文件 ID 查询详情（可验证详情能力独立调用） */
  const handleQueryDetail = async () => {
    const id = queryId.trim()
    if (!id) {
      message.warning('请输入文件 ID')
      return
    }
    const data = await loadDetail(id)
    if (data) message.success('查询成功')
  }

  return (
    <PageContainer
      title="文件上传"
      description="演示 golib ginupload 的完整路由能力：普通上传 / 上传任务分片上传（> 8 MB 自动分片）、文件详情、三种取回方式（serve / redirect / presign-url）与上传任务调试"
    >
      <Space orientation="vertical" size="large" style={{ width: '100%' }}>
        {/* ① 上传区 */}
        <Upload.Dragger
          name="file"
          multiple={false}
          maxCount={1}
          showUploadList={false}
          customRequest={customRequest}
          disabled={uploading}
          style={{ maxWidth: 640 }}
        >
          <p style={{ margin: 0, color: tokens.textSecondary, fontSize: 28, lineHeight: 1 }}>⬆</p>
          <p style={{ margin: '8px 0 0', color: tokens.text }}>点击或拖拽文件到此处上传</p>
          <p style={{ margin: '4px 0 0', color: tokens.textPlaceholder, fontSize: tokens.fontSizeTag }}>
            单文件上传；超过 8 MB 自动切换分片上传；同内容文件自动复用已有内容
          </p>
        </Upload.Dragger>

        {uploading && progressText ? (
          <p style={{ margin: 0, color: tokens.textSecondary, fontSize: tokens.fontSizeTag }} role="status">
            {progressText}
          </p>
        ) : null}

        {/* ② 文件详情（仅在存在详情时渲染，避免 e2e 在上传失败时误判「文件信息」出现） */}
        {detail ? (
          <Descriptions
            bordered
            column={1}
            size="small"
            title="文件信息"
            styles={{ label: labelStyle }}
          >
            <Descriptions.Item label="文件 ID">
              <span style={monoStyle}>{detail.file_id}</span>
            </Descriptions.Item>
            <Descriptions.Item label="内容哈希">
              <Tooltip title={detail.content_hash}>
                <span style={{ ...monoStyle, wordBreak: 'break-all' }}>
                  {detail.content_hash || '-'}
                </span>
              </Tooltip>
            </Descriptions.Item>
            <Descriptions.Item label="文件名">{detail.name || '-'}</Descriptions.Item>
            <Descriptions.Item label="业务场景">{detail.scene || '-'}</Descriptions.Item>
            <Descriptions.Item label="文件大小">
              {formatSize(detail.size)}
              <span style={{ color: tokens.textPlaceholder, marginLeft: 8 }}>
                （{detail.size} 字节）
              </span>
            </Descriptions.Item>
            <Descriptions.Item label="MIME 类型">{detail.mime_type || '-'}</Descriptions.Item>
            <Descriptions.Item label="创建时间">{detail.created_at || '-'}</Descriptions.Item>
            <Descriptions.Item label="更新时间">{detail.updated_at || '-'}</Descriptions.Item>
            <Descriptions.Item label="操作">
              <Space wrap>
                <Button size="small" onClick={handleDownload}>
                  下载
                </Button>
                <Button size="small" loading={detailLoading} onClick={handleRefresh}>
                  刷新详情
                </Button>
                <Popconfirm title="确认删除该文件？" onConfirm={handleDelete}>
                  <Button size="small" danger>
                    删除
                  </Button>
                </Popconfirm>
              </Space>
            </Descriptions.Item>
          </Descriptions>
        ) : null}

        {/* 按文件 ID 查询详情：验证详情接口可独立调用 */}
        <div style={{ maxWidth: 640 }}>
          <Space.Compact style={{ width: '100%' }}>
            <Input
              placeholder="输入任意文件 ID 查询详情"
              value={queryId}
              allowClear
              onChange={(e) => setQueryId(e.target.value)}
              onPressEnter={handleQueryDetail}
              style={monoStyle}
            />
            <Button type="primary" loading={detailLoading} onClick={handleQueryDetail}>
              查询
            </Button>
          </Space.Compact>
        </div>

        {/* ③ 下载与访问方式（仅在有详情时展示，针对当前文件；key 随 file_id 变化以重置本地状态） */}
        {detail ? (
          <AccessMethods
            key={detail.file_id}
            fileId={detail.file_id}
          />
        ) : null}

        {/* ④ 上传任务调试（key 随最近一次分片上传任务变化以重置输入与结果） */}
        <PartsDebug key={lastUploadId || '__empty__'} defaultUploadId={lastUploadId} />
      </Space>
    </PageContainer>
  )
}
