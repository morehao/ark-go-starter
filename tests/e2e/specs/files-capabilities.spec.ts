import { createHash, randomBytes } from 'node:crypto'
import { test, expect } from '../fixtures/base'
import {
  API_BASE,
  abortUpload,
  completeUploadDirect,
  createUploadDirect,
  deleteFile,
  getFileDetail,
  getUploadDetail,
  listUploadParts,
  presignFile,
  presignUploadPart,
  presignUploadPut,
  serveFile,
  uploadFileDirect,
} from '../support/api'

/**
 * 文件服务 · 完整路由能力（对应页面 ② 详情 / ③ 三种取回方式 / ④ 上传任务调试）。
 *
 * golib v1.43.7 契约：
 * - 文件详情 fileDetailResponse：file_id/content_hash/name/scene/size/mime_type/时间；
 *   旧 status / storage_uri / multipart_upload_id 已删除。
 * - 取回方式只保留路径形式：GET /files/{id}/serve、GET /files/{id}/redirect、POST /files/{id}/presign-url；
 *   query 形式 /files/serve|redirect 已删除。
 * - 分片/预签名上传走 /uploads 上传任务：POST /uploads、GET /uploads/{uploadID}、
 *   POST /uploads/{uploadID}/presign-url|parts、GET /uploads/{uploadID}/parts、
 *   POST /uploads/{uploadID}/complete、DELETE /uploads/{uploadID}。
 *
 * 造数走 REST（uploadFileDirect / createUploadDirect）而不是 UI，聚焦能力本身；
 * 每个用例 afterEach 按 file_id 删除文件。
 */

const FILE_PREFIX = 'e2e-caps'

/** 计算文本内容的 sha256（小写 hex），与后端 content_hash 语义一致。 */
function sha256Hex(content: string): string {
  return createHash('sha256').update(content).digest('hex')
}

/** 进入文件上传页（菜单项文案固定为「文件上传」）。 */
async function gotoFiles(page: import('@playwright/test').Page) {
  await page.goto('/')
  await page.getByRole('menuitem', { name: '文件上传' }).click()
  await expect(page.getByRole('heading', { name: '文件上传', level: 4 })).toBeVisible()
}

/** 向预签名 URL 发起分片 PUT，返回 ETag（响应体优先，其次 ETag 头）。 */
async function putPartBody(
  presigned: { url: string; method?: string; headers?: Record<string, string[]> },
  body: Uint8Array,
): Promise<{ status: number; etag: string }> {
  const putHeaders = new Headers()
  for (const [k, vals] of Object.entries(presigned.headers ?? {})) {
    for (const v of Array.isArray(vals) ? vals : [String(vals)]) putHeaders.append(k, v)
  }
  const put = await fetch(presigned.url, {
    method: presigned.method || 'PUT',
    headers: putHeaders,
    // 用 Blob 包装：避免 Uint8Array<ArrayBufferLike> 与 BodyInit 的类型不兼容
    body: new Blob([new Uint8Array(body)]),
  })
  const text = await put.text()
  if (put.status !== 200) return { status: put.status, etag: '' }
  const payload = JSON.parse(text) as { data?: { etag?: string } }
  const etag = payload.data?.etag ?? put.headers.get('etag')?.replace(/"/g, '') ?? ''
  return { status: put.status, etag }
}

test.describe('文件服务 · 完整路由能力', () => {
  const createdIDs: string[] = []
  const createdUploadIDs: string[] = []

  test.afterEach(async () => {
    for (const id of createdIDs.splice(0)) {
      await deleteFile(id).catch(() => undefined)
    }
    // 取消仍处于 uploading 的上传任务，避免残留半截分片会话（已完成/已取消的任务忽略错误）。
    for (const id of createdUploadIDs.splice(0)) {
      await abortUpload(id).catch(() => undefined)
    }
  })

  test('详情：GET /files/{id} 返回 fileDetailResponse 字段且与上传内容一致', async () => {
    const name = `${FILE_PREFIX}-detail-${Date.now()}.txt`
    const content = `detail payload ${name}\n`
    const hash = sha256Hex(content)
    const rec = await uploadFileDirect(name, Buffer.from(content), hash)
    createdIDs.push(rec.file_id)

    const detail = await getFileDetail(rec.file_id)
    expect(detail.file_id).toBe(rec.file_id)
    expect(detail.content_hash).toBe(hash)
    expect(detail.name).toBe(name)
    expect(detail.scene).toBe('')
    expect(detail.size).toBe(Buffer.byteLength(content))
    expect(detail.mime_type, 'mime_type 由服务端按内容识别').toBe('text/plain; charset=utf-8')
    expect(detail.created_at).toBeTruthy()
    expect(detail.updated_at).toBeTruthy()
    // 新契约不再暴露旧字段
    expect('status' in detail).toBe(false)
    expect('storage_uri' in detail).toBe(false)
    expect('multipart_upload_id' in detail).toBe(false)
  })

  test('presign-url：返回的地址可安全获取文件内容', async () => {
    const name = `${FILE_PREFIX}-presign-${Date.now()}.txt`
    const content = `presign payload ${name}\n`
    const rec = await uploadFileDirect(name, Buffer.from(content), sha256Hex(content))
    createdIDs.push(rec.file_id)

    const presigned = await presignFile(rec.file_id)
    expect(presigned.url, 'presign-url 必须返回 url').toBeTruthy()
    // local 驱动的预签名 url 指向本服务的 /v1/demo/objects/...（含 token/expires）
    expect(new URL(presigned.url).pathname).toContain('/v1/demo/objects/')
    expect(presigned.expires_in).toBeGreaterThan(0)

    // 预签名 GET 应能读回原文内容（token 覆盖读操作）
    const got = await fetch(presigned.url)
    expect(got.status).toBe(200)
    expect(await got.text()).toBe(content)
  })

  test('redirect：路径形式 302 到可读文件 URL', async () => {
    const name = `${FILE_PREFIX}-redirect-${Date.now()}.txt`
    const content = `redirect payload ${name}\n`
    const rec = await uploadFileDirect(name, Buffer.from(content), sha256Hex(content))
    createdIDs.push(rec.file_id)

    const pathRedirect = await fetch(`${API_BASE}/v1/demo/files/${rec.file_id}/redirect`, {
      redirect: 'manual',
    })
    expect(pathRedirect.status).toBe(302)
    const loc = pathRedirect.headers.get('location') ?? ''
    expect(loc).toBeTruthy()

    // 跟随 Location 能读到原文
    const followed = await fetch(loc)
    expect(followed.status).toBe(200)
    expect(await followed.text()).toBe(content)
  })

  test('serve：路径形式直出原文（与详情哈希一致）', async () => {
    const name = `${FILE_PREFIX}-serve-${Date.now()}.txt`
    const content = `serve payload ${name}\n`
    const rec = await uploadFileDirect(name, Buffer.from(content), sha256Hex(content))
    createdIDs.push(rec.file_id)

    const byPath = await serveFile(rec.file_id)
    expect(byPath.status).toBe(200)
    expect(byPath.text).toBe(content)
    expect(byPath.contentType).toContain('text/plain')
  })

  test('已删除的旧端点：exists-by-hash、query 形式 serve/redirect、按文件 ID 查分片均不可用', async () => {
    const name = `${FILE_PREFIX}-removed-${Date.now()}.txt`
    const content = `removed endpoints ${name}\n`
    const rec = await uploadFileDirect(name, Buffer.from(content), sha256Hex(content))
    createdIDs.push(rec.file_id)

    // POST /files/exists-by-hash（v1.43.5 的查重端点）已删除
    const existsResp = await fetch(`${API_BASE}/v1/demo/files/exists-by-hash`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ content_hash: sha256Hex(content) }),
    })
    expect([404, 405]).toContain(existsResp.status)

    // query 形式 /files/serve?file_id= 与 /files/redirect?file_id= 已删除：
    // 这两个路径会落到 GET /files/:id（id 分别是 "serve" / "redirect"），返回 file not found
    // 的 JSON 业务错误，而不是直出内容或 302。
    const serveQuery = await fetch(`${API_BASE}/v1/demo/files/serve?file_id=${rec.file_id}`)
    expect(serveQuery.status).not.toBe(302)
    const serveQueryBody = (await serveQuery.json()) as { code: number; msg: string }
    expect(serveQueryBody.code).not.toBe(0)
    expect(serveQueryBody.msg).toContain('file not found')
    const redirectQuery = await fetch(
      `${API_BASE}/v1/demo/files/redirect?file_id=${rec.file_id}`,
      { redirect: 'manual' },
    )
    expect(redirectQuery.status).not.toBe(302)
    const redirectQueryBody = (await redirectQuery.json()) as { code: number; msg: string }
    expect(redirectQueryBody.code).not.toBe(0)

    // 旧的按文件 ID 列举分片 GET /files/{id}/parts 已删除（现在是 /uploads/{uploadID}/parts）
    const oldParts = await fetch(`${API_BASE}/v1/demo/files/${rec.file_id}/parts`)
    expect([404, 405]).toContain(oldParts.status)
  })

  test('multipart 上传任务：create → parts → 列举分片 → complete → 详情字段与内容一致', async () => {
    const name = `${FILE_PREFIX}-big-${Date.now()}.bin`
    const content = randomBytes(9 * 1024 * 1024)
    const hash = createHash('sha256').update(content).digest('hex')

    // 创建 multipart 上传任务：uploadDetailResponse，完成前无 file_id
    const task = await createUploadDirect({
      mode: 'multipart',
      name,
      scene: 'e2e-caps',
      expected_hash: hash,
      expected_size: content.length,
    })
    expect(task.upload_id, '创建任务必须返回 upload_id').toBeTruthy()
    expect(task.file_id, '完成前不应有 file_id').toBeUndefined()
    expect(task.mode).toBe('multipart')
    expect(task.status).toBe('uploading')
    expect(task.name).toBe(name)
    expect(task.scene).toBe('e2e-caps')
    expect(task.expected_hash).toBe(hash)
    expect(task.expected_size).toBe(content.length)
    expect(task.expires_at).toBeTruthy()
    expect(task.completed_at).toBeUndefined()

    // 8 MiB 分片：9 MiB 内容 → 两片
    const PART_SIZE = 8 * 1024 * 1024
    const partsTotal = Math.ceil(content.length / PART_SIZE)
    const parts: Array<{ part_number: number; etag: string }> = []
    for (let i = 0; i < partsTotal; i += 1) {
      const partNumber = i + 1
      const presigned = await presignUploadPart(task.upload_id, partNumber)
      expect(presigned.url, '分片预签名必须返回 url').toBeTruthy()
      expect(presigned.method).toBe('PUT')
      const slice = content.subarray(i * PART_SIZE, Math.min((i + 1) * PART_SIZE, content.length))
      const { status, etag } = await putPartBody(presigned, slice)
      expect(status).toBe(200)
      expect(etag, '分片 PUT 必须返回 etag').toBeTruthy()
      parts.push({ part_number: partNumber, etag })
    }

    // complete 之前列举已上传分片：GET /uploads/{uploadID}/parts
    const listedBeforeComplete = await listUploadParts(task.upload_id, { maxParts: 100 })
    expect(listedBeforeComplete.parts.length, '会话活跃时应能列举到已上传分片').toBe(partsTotal)
    expect(listedBeforeComplete.parts.map((p) => p.part_number)).toEqual(
      parts.map((p) => p.part_number),
    )
    expect(listedBeforeComplete.parts.every((p) => p.etag)).toBe(true)
    expect(typeof listedBeforeComplete.is_truncated).toBe('boolean')

    // 完成任务：返回 fileDetailResponse（无 status/storage_uri/multipart_upload_id）
    const file = await completeUploadDirect(task.upload_id, parts)
    createdIDs.push(file.file_id)
    createdUploadIDs.push(task.upload_id)
    expect(file.file_id).toBeTruthy()
    expect(file.content_hash).toBe(hash)
    expect(file.name).toBe(name)
    expect(file.scene).toBe('e2e-caps')
    expect(file.size).toBe(content.length)
    expect(file.mime_type).toBeTruthy()
    expect(file.created_at).toBeTruthy()
    expect(file.updated_at).toBeTruthy()
    expect('status' in file).toBe(false)
    expect('storage_uri' in file).toBe(false)
    expect('multipart_upload_id' in file).toBe(false)

    // 上传任务详情：完成后 status=completed、回填 file_id/completed_at
    const finished = await getUploadDetail(task.upload_id)
    expect(finished.file_id).toBe(file.file_id)
    expect(finished.status).toBe('completed')
    expect(finished.completed_at).toBeTruthy()
    expect(finished.scene).toBe('e2e-caps')

    // complete 成功后分片会话被清理，此时再列举分片应报错（页面据此提示「无分片可列举」）
    const afterComplete = await listUploadParts(task.upload_id).catch(() => null)
    expect(afterComplete, 'complete 后分片会话已清理，再列举应报错').toBeNull()

    // 对照：普通上传不产生上传任务；拿 file_id 当 upload_id 查任务/列分片应报错
    const normalName = `${FILE_PREFIX}-normal-${Date.now()}.txt`
    const normalContent = `normal ${normalName}\n`
    const normalRec = await uploadFileDirect(
      normalName,
      Buffer.from(normalContent),
      sha256Hex(normalContent),
    )
    createdIDs.push(normalRec.file_id)
    const missingTask = await getUploadDetail(normalRec.file_id).catch(() => null)
    expect(missingTask, '普通上传返回的 file_id 不是 upload_id，查询任务应报错').toBeNull()
  })

  test('presigned 上传任务：create → presign-url → PUT 直传 → complete（无 parts）', async () => {
    const name = `${FILE_PREFIX}-presigned-${Date.now()}.txt`
    const content = `presigned task payload ${name}\n`
    const hash = sha256Hex(content)

    const task = await createUploadDirect({
      mode: 'presigned',
      name,
      scene: 'e2e-caps-presigned',
      expected_hash: hash,
      expected_size: Buffer.byteLength(content),
    })
    expect(task.upload_id).toBeTruthy()
    expect(task.mode).toBe('presigned')
    expect(task.status).toBe('uploading')
    createdUploadIDs.push(task.upload_id)

    // 获取整个对象的预签名直传地址（POST /uploads/{uploadID}/presign-url）
    const presigned = await presignUploadPut(task.upload_id)
    expect(presigned.url).toBeTruthy()
    expect(presigned.method).toBe('PUT')
    const put = await putPartBody(presigned, new Uint8Array(Buffer.from(content)))
    expect(put.status, '预签名直传 PUT 应成功').toBe(200)

    // 完成上传任务：presigned 模式无需回传 parts
    const file = await completeUploadDirect(task.upload_id)
    createdIDs.push(file.file_id)
    expect(file.content_hash).toBe(hash)
    expect(file.name).toBe(name)
    expect(file.scene).toBe('e2e-caps-presigned')
    expect(file.size).toBe(Buffer.byteLength(content))

    // 直出内容与上传一致
    const served = await serveFile(file.file_id)
    expect(served.status).toBe(200)
    expect(served.text).toBe(content)
  })

  test('UI 冒烟：上传后详情字段展示 + presign-url 按钮回显可用地址 + 上传任务调试区可见', async ({
    page,
  }) => {
    const name = `${FILE_PREFIX}-ui-${Date.now()}.txt`
    const content = `ui smoke ${name}\n`
    await gotoFiles(page)

    // 经 UI 上传（隐藏 input），等待普通上传接口响应
    const [uploadResp] = await Promise.all([
      page.waitForResponse((r) => {
        const path = new URL(r.url()).pathname
        return r.request().method() === 'POST' && path.endsWith('/v1/demo/files')
      }),
      page.locator('input[type="file"]').setInputFiles({
        name,
        mimeType: 'text/plain',
        buffer: Buffer.from(content),
      }),
    ])
    const uploadBody = (await uploadResp.json()) as {
      code: number
      data?: { file_id?: string; content_hash?: string }
    }
    expect(uploadBody.code).toBe(0)
    expect(uploadBody.data?.content_hash).toBe(sha256Hex(content))
    createdIDs.push(uploadBody.data!.file_id!)

    // ② 详情区：标题 + 文件名 + 内容哈希/业务场景字段；不再有「已完成」状态 Tag
    await expect(page.getByText('文件信息', { exact: true })).toBeVisible()
    await expect(page.getByText(name, { exact: true })).toBeVisible()
    await expect(page.getByText('内容哈希', { exact: true })).toBeVisible()
    await expect(page.getByText('业务场景', { exact: true })).toBeVisible()
    await expect(page.getByText('已完成', { exact: true })).toHaveCount(0)
    // 详情不再展示旧字段
    await expect(page.getByText('存储 URI', { exact: true })).toHaveCount(0)
    await expect(page.getByText('上传会话 ID', { exact: true })).toHaveCount(0)

    // ③ 访问方式区出现 presign-url 按钮，点击后回显 URL（本页渲染「URL：」+ 可点「打开」）
    await expect(page.getByText('下载与访问方式', { exact: true })).toBeVisible()
    const presignBtn = page.getByRole('button', { name: '获取预签名下载地址' })
    await expect(presignBtn).toBeVisible()
    const [presignResp] = await Promise.all([
      page.waitForResponse(
        (r) => /\/v1\/demo\/files\/[^/]+\/presign-url$/.test(new URL(r.url()).pathname),
      ),
      presignBtn.click(),
    ])
    const presignBody = (await presignResp.json()) as { code: number; data?: { url?: string } }
    expect(presignBody.code).toBe(0)
    expect(presignBody.data?.url).toBeTruthy()
    // 回显区出现该 url 文本（截断也可能，用包含 pathname 的关键片段）
    await expect(page.getByText('/v1/demo/objects/', { exact: false })).toBeVisible()

    // ④ 上传任务调试区可见（使用 /uploads/{uploadID} 语义）
    await expect(page.getByText('上传任务调试', { exact: true })).toBeVisible()
    await expect(page.getByRole('button', { name: '查询上传任务' })).toBeVisible()
  })
})
