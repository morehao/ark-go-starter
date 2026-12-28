import { useState } from 'react'
import {
  App,
  Button,
  Descriptions,
  Input,
  InputNumber,
  Space,
  Table,
  Tooltip,
  type TableColumnsType,
} from 'antd'
import { tokens } from '@ark-go-starter/ui'
import { getUploadDetail, listUploadParts } from '@ark-go-starter/api'
import type { ListPartsResp, MultipartPartInfo, UploadDetail } from '@ark-go-starter/types'
import { localizeError } from '../../utils/errorMessage'

/** 等宽字体样式（upload_id / hash 专用） */
const monoStyle = { fontFamily: 'ui-monospace, monospace' as const }

/** 上传任务信息区标签列样式 */
const labelStyle = { width: 140, color: tokens.textSecondary }

export interface PartsDebugProps {
  // 默认带入的 upload_id（最近一次分片上传任务；无则空，可手工输入）
  defaultUploadId: string
}

/** 渲染可能为空的文本字段 */
function textOrDash(value?: string | number | null): string | number {
  if (value === undefined || value === null || value === '') return '-'
  return value
}

/**
 * ④ 上传任务调试：调用 GET /demo/uploads/{uploadID} 查看任务详情，
 * 并对 multipart 任务调用 GET /demo/uploads/{uploadID}/parts 列举已上传分片。
 *
 * 普通上传（POST /files）不产生上传任务，没有 upload_id 可查；分片任务完成后
 * 存储端会话可能已清理，此时任务详情仍可查、分片列表会报错/为空，属正常。
 */
export default function PartsDebug({ defaultUploadId }: PartsDebugProps) {
  const { message } = App.useApp()
  // 目标 upload_id（默认带入最近一次分片上传任务）
  const [uploadId, setUploadId] = useState(defaultUploadId)
  // 单页最大条数（可选）
  const [maxParts, setMaxParts] = useState<number | null>(null)
  // 分页游标（可选）
  const [partNumberMarker, setPartNumberMarker] = useState<number | null>(null)
  // 列举结果
  const [result, setResult] = useState<ListPartsResp | null>(null)
  // 上传任务详情（uploadDetailResponse）
  const [task, setTask] = useState<UploadDetail | null>(null)
  // 请求中状态
  const [loading, setLoading] = useState(false)
  // 是否已查询过（用于空态文案区分）
  const [queried, setQueried] = useState(false)

  /** 查询上传任务详情，并对 multipart 任务列举已上传分片 */
  const runQuery = async (marker?: number) => {
    const id = uploadId.trim()
    if (!id) {
      message.warning('请输入上传任务 ID')
      return
    }
    setLoading(true)
    try {
      const detail = await getUploadDetail(id)
      setTask(detail)
      if (detail.mode === 'multipart') {
        try {
          const data = await listUploadParts(id, {
            maxParts: maxParts ?? undefined,
            partNumberMarker: marker ?? partNumberMarker ?? undefined,
          })
          setResult(data)
        } catch (e) {
          // 分片会话已结束（完成/过期/取消）或存储端不支持列举时，任务详情仍展示
          setResult(null)
          message.info(localizeError(e, '该上传任务无法列举分片（会话已结束或不是分片上传）'))
        }
      } else {
        setResult(null)
      }
      setQueried(true)
    } catch (e) {
      setTask(null)
      setResult(null)
      setQueried(true)
      message.error(localizeError(e, '上传任务不存在或已删除'))
    } finally {
      setLoading(false)
    }
  }

  /** 点击「下一页」：用 next_part_number_marker 继续列举 */
  const handleNextPage = () => {
    if (!result?.next_part_number_marker) return
    setPartNumberMarker(result.next_part_number_marker)
    void runQuery(result.next_part_number_marker)
  }

  const columns: TableColumnsType<MultipartPartInfo> = [
    {
      title: '分片编号',
      dataIndex: 'part_number',
      width: 120,
      render: (value: number) => <span style={monoStyle}>{value}</span>,
    },
    {
      title: 'ETag',
      dataIndex: 'etag',
      ellipsis: { showTitle: false },
      render: (value: string) => (
        <Tooltip title={value}>
          <span style={monoStyle}>{value}</span>
        </Tooltip>
      ),
    },
  ]

  return (
    <Space orientation="vertical" size="middle" style={{ width: '100%' }}>
      <div style={{ color: tokens.text, fontSize: tokens.fontSizeBody, fontWeight: 500 }}>上传任务调试</div>
      <Space wrap align="end">
        <div>
          <div style={{ color: tokens.textSecondary, fontSize: tokens.fontSizeTag, marginBottom: 4 }}>上传任务 ID</div>
          <Input
            placeholder="输入要查询的上传任务 ID"
            value={uploadId}
            allowClear
            onChange={(e) => setUploadId(e.target.value)}
            onPressEnter={() => void runQuery()}
            style={{ ...monoStyle, width: 320 }}
          />
        </div>
        <div>
          <div style={{ color: tokens.textSecondary, fontSize: tokens.fontSizeTag, marginBottom: 4 }}>max_parts</div>
          <InputNumber
            min={1}
            placeholder="可选"
            value={maxParts}
            onChange={(v) => setMaxParts(v)}
            style={{ width: 120 }}
          />
        </div>
        <div>
          <div style={{ color: tokens.textSecondary, fontSize: tokens.fontSizeTag, marginBottom: 4 }}>
            part_number_marker
          </div>
          <InputNumber
            min={1}
            placeholder="可选"
            value={partNumberMarker}
            onChange={(v) => setPartNumberMarker(v)}
            style={{ width: 140 }}
          />
        </div>
        <Button type="primary" loading={loading} onClick={() => void runQuery()}>
          查询上传任务
        </Button>
      </Space>

      {task ? (
        <Descriptions
          bordered
          column={1}
          size="small"
          title="上传任务信息"
          styles={{ label: labelStyle }}
        >
          <Descriptions.Item label="上传任务 ID">
            <span style={monoStyle}>{task.upload_id}</span>
          </Descriptions.Item>
          <Descriptions.Item label="文件 ID">
            <span style={monoStyle}>{textOrDash(task.file_id)}</span>
          </Descriptions.Item>
          <Descriptions.Item label="模式">{textOrDash(task.mode)}</Descriptions.Item>
          <Descriptions.Item label="状态">{textOrDash(task.status)}</Descriptions.Item>
          <Descriptions.Item label="文件名">{textOrDash(task.name)}</Descriptions.Item>
          <Descriptions.Item label="业务场景">{textOrDash(task.scene)}</Descriptions.Item>
          <Descriptions.Item label="预期内容哈希">
            <Tooltip title={task.expected_hash}>
              <span style={{ ...monoStyle, wordBreak: 'break-all' }}>
                {textOrDash(task.expected_hash)}
              </span>
            </Tooltip>
          </Descriptions.Item>
          <Descriptions.Item label="预期文件大小">{textOrDash(task.expected_size)}</Descriptions.Item>
          <Descriptions.Item label="截止时间">{textOrDash(task.expires_at)}</Descriptions.Item>
          <Descriptions.Item label="完成时间">{textOrDash(task.completed_at)}</Descriptions.Item>
        </Descriptions>
      ) : null}

      <div style={{ color: tokens.textSecondary, fontSize: tokens.fontSizeTag }}>已上传分片</div>
      <Table<MultipartPartInfo>
        rowKey="part_number"
        size="small"
        columns={columns}
        dataSource={result?.parts ?? []}
        loading={loading}
        tableLayout="fixed"
        scroll={{ x: 420 }}
        pagination={false}
        locale={{
          emptyText: queried ? '无分片可列举（非分片任务或会话已结束）' : '尚未查询上传任务',
        }}
      />

      {result?.is_truncated ? (
        <Space size={8} wrap>
          <span style={{ color: tokens.textSecondary, fontSize: tokens.fontSizeTag }}>
            结果被截断，下一页起点：next_part_number_marker =
            <span style={monoStyle}>{result.next_part_number_marker ?? '-'}</span>
          </span>
          <Button size="small" onClick={handleNextPage} disabled={!result.next_part_number_marker}>
            下一页
          </Button>
        </Space>
      ) : null}
    </Space>
  )
}
