import { createHash, randomBytes } from 'node:crypto'
import { test, expect } from '../fixtures/base'
import { API_BASE, deleteFile, serveFile, uploadFileDirect } from '../support/api'

/**
 * 文件上传页 · 全流程（上传 → 展示文件信息 → 下载 → 删除，含重名与可选 content_hash 预期值）。
 *
 * golib v1.43.7 契约重点：
 * - POST /v1/demo/files 的 content_hash 是**可选预期值**：不传由服务端实测计算权威哈希；
 *   传了但内容不一致会被拒绝（HTTP 409 + content hash mismatch）。
 * - 文件详情返回 fileDetailResponse：file_id/content_hash/name/scene/size/mime_type/时间；
 *   不再有 status / storage_uri / multipart_upload_id。
 * - 大文件走 /v1/demo/uploads 上传任务：创建任务（upload_id）→ 分片预签名 PUT →
 *   complete 合并（返回 fileDetailResponse）；失败以 DELETE /uploads/{uploadID} 取消任务。
 *
 * 断言定位说明（避免 strict mode 误伤）：
 * - 「文件信息」既是 Descriptions 标题、也出现在 PageContainer description 里 → 用 exact: true；
 * - file_id 直接从上传响应体取，不靠肉眼文本正则；
 * - Popconfirm 的「确定」按钮用 .ant-popconfirm 限定作用域；antd 两字按钮会插空格 → 用 /删\s*除/；
 * - 下载断言分两层：UI 点击「下载」触发浏览器 download 事件（文件名正确）+ 直接请求 /serve 校验内容字节一致。
 *
 * 数据：文件名带 e2e- 前缀 + 时间戳；用例内 UI 删除，afterEach 走接口按 id 兜底清理。
 */
const FILE_PREFIX = 'e2e-upload'

interface UploadResp {
  code: number
  msg: string
  data?: {
    file_id?: string
    content_hash?: string
    name?: string
    scene?: string
    size?: number
    mime_type?: string
    created_at?: string
    updated_at?: string
  }
}

/** 计算内容 sha256（与页面 sha256Hex 等价），用于预期哈希与后端记录对账。 */
function sha256Hex(content: string): string {
  return createHash('sha256').update(content).digest('hex')
}

/** 计算二进制内容的 sha256，用于与后端记录的 content_hash / 直出内容对账。 */
function sha256Buffer(buffer: Buffer): string {
  return createHash('sha256').update(buffer).digest('hex')
}

/** 与页面阈值一致：> 8 MiB 走分片上传；9 MiB 文件配合 8 MiB 分片正好两片。 */
const BIG_FILE_BYTES = 9 * 1024 * 1024

/** 判断某个响应是否为「第 N 片」的预签名请求（按请求体 part_number 区分）。 */
function isPresignPartResponse(
  response: import('@playwright/test').Response,
  partNumber: number,
): boolean {
  const path = new URL(response.url()).pathname
  if (response.request().method() !== 'POST' || !path.endsWith('/parts')) return false
  const postData = response.request().postData()
  if (!postData) return false
  try {
    return (JSON.parse(postData) as { part_number?: number }).part_number === partNumber
  } catch {
    return false
  }
}

/** 进入文件上传页。 */
async function gotoFiles(page: import('@playwright/test').Page) {
  await page.goto('/')
  await page.getByRole('menuitem', { name: '文件上传' }).click()
  await expect(page.getByRole('heading', { name: '文件上传', level: 4 })).toBeVisible()
}

/** 通过 antd Upload 的隐藏 input 选文件，返回上传接口响应。 */
async function uploadViaUI(
  page: import('@playwright/test').Page,
  fileName: string,
  content: string,
): Promise<UploadResp> {
  const [uploadResp] = await Promise.all([
    page.waitForResponse((r) => {
      // 精确匹配普通上传端点 POST /v1/demo/files（pathname 恰好以 /v1/demo/files 结尾）。
      // 页面还会调用 /files/{id}、/files/{id}/serve 等子资源；必须按 path 精确匹配。
      const path = new URL(r.url()).pathname
      return r.request().method() === 'POST' && path.endsWith('/v1/demo/files')
    }),
    page.locator('input[type="file"]').setInputFiles({
      name: fileName,
      mimeType: 'text/plain',
      buffer: Buffer.from(content),
    }),
  ])
  const body = (await uploadResp.json()) as UploadResp
  expect(body.code, `上传接口返回业务错误：${body.msg}`).toBe(0)
  await expect(page.getByText('上传成功').first()).toBeVisible()
  return body
}

test.describe('文件上传 · 全流程', () => {
  const uploadedFileIDs: string[] = []

  test.afterEach(async () => {
    // 兜底清理：用例中途失败时 UI 删除可能没走到，这里用接口把残留文件删掉。
    for (const id of uploadedFileIDs.splice(0)) {
      await deleteFile(id).catch(() => undefined)
    }
  })

  test('上传 → 展示文件信息 → 下载内容一致 → 删除', async ({ page, request }) => {
    const fileName = `${FILE_PREFIX}-${Date.now()}.txt`
    const content = `e2e upload payload ${fileName}\nline2\n`

    await gotoFiles(page)
    const body = await uploadViaUI(page, fileName, content)
    const fileID = body.data?.file_id
    expect(fileID, '上传响应必须带 file_id').toBeTruthy()
    // 响应已是 fileDetailResponse：实测哈希/大小/场景齐全，旧 status/storage_uri/multipart_upload_id 不再出现
    expect(body.data?.content_hash).toBe(sha256Hex(content))
    expect(body.data?.size).toBe(Buffer.byteLength(content))
    expect(body.data?.scene).toBeDefined()
    expect('status' in (body.data ?? {})).toBe(false)
    expect('storage_uri' in (body.data ?? {})).toBe(false)
    uploadedFileIDs.push(fileID!)

    // 文件信息面板：标题 exact、文件名回显、业务场景字段（新响应字段）可见
    await expect(page.getByText('文件信息', { exact: true })).toBeVisible()
    await expect(page.getByText(fileName, { exact: true })).toBeVisible()
    await expect(page.getByText('业务场景', { exact: true })).toBeVisible()
    await expect(page.getByText('内容哈希', { exact: true })).toBeVisible()
    // 详情拉取完成后下载按钮可见（file_id → GET 详情链路通）
    await expect(page.getByRole('button', { name: '下 载', exact: true })).toBeVisible()

    // 下载：UI 点击触发浏览器 download 事件，文件名应与上传文件名一致
    const [download] = await Promise.all([
      page.waitForEvent('download'),
      page.getByRole('button', { name: '下 载', exact: true }).click(),
    ])
    expect(download.suggestedFilename()).toBe(fileName)
    expect(download.url()).toContain(`/v1/demo/files/${fileID}/serve`)

    // /serve 直出内容必须与上传内容逐字节一致（端到端内容正确性）
    const served = await serveFile(fileID!)
    expect(served.status).toBe(200)
    expect(served.contentType).toContain('text/plain')
    expect(served.text).toBe(content)

    // 删除：Popconfirm 二次确认
    await page.getByRole('button', { name: /删\s*除/ }).click()
    await page
      .locator('.ant-popconfirm')
      .getByRole('button', { name: /确\s*定|OK/i })
      .click()
    await expect(page.getByText('删除成功')).toBeVisible()
    await expect(page.getByText(fileName, { exact: true })).toHaveCount(0)

    // 删除语义复核：详情接口返回业务错误、serve 不再返回文件内容
    const detailResp = await request.get(`/v1/demo/files/${fileID}`)
    expect(detailResp.status()).toBe(200)
    expect(((await detailResp.json()) as { code: number }).code).not.toBe(0)
    const servedAfterDelete = await serveFile(fileID!)
    expect(servedAfterDelete.status).toBe(200)
    expect(servedAfterDelete.text).not.toBe(content)

    // 已删除则无需兜底
    uploadedFileIDs.length = 0
  })

  test('同名不同内容二次上传：两条记录各自可下载，内容不串', async ({ page }) => {
    const stamp = Date.now()
    const fileName = `${FILE_PREFIX}-same-name-${stamp}.txt`
    const firstContent = `first content ${stamp}\n`
    const secondContent = `second content ${stamp}\n`

    await gotoFiles(page)
    const first = await uploadViaUI(page, fileName, firstContent)
    const firstID = first.data?.file_id
    expect(firstID).toBeTruthy()
    uploadedFileIDs.push(firstID!)

    // 同名不同内容仍应上传成功（不做文件名唯一约束），且拿到新的 file_id
    const second = await uploadViaUI(page, fileName, secondContent)
    const secondID = second.data?.file_id
    expect(secondID, '第二次上传应返回 file_id').toBeTruthy()
    uploadedFileIDs.push(secondID!)

    // 面板展示的是最新一次上传的文件名
    await expect(page.getByText(fileName, { exact: true })).toBeVisible()

    // 两次内容各自可下载、互不覆盖
    const servedFirst = await serveFile(firstID!)
    const servedSecond = await serveFile(secondID!)
    expect(servedFirst.text).toBe(firstContent)
    expect(servedSecond.text).toBe(secondContent)
  })

  test('content_hash 可选预期值：缺省上传成功、错误哈希 409、同内容重复上传新建逻辑文件', async ({
    page,
  }) => {
    const fileName = `${FILE_PREFIX}-hash-${Date.now()}.txt`
    const content = Buffer.from(`optional content_hash payload ${Date.now()}\n`)
    const hash = sha256Buffer(content)

    // ① 不传 content_hash：服务端读取内容并计算权威哈希，返回 fileDetailResponse
    const first = await uploadFileDirect(fileName, content)
    uploadedFileIDs.push(first.file_id)
    expect(first.file_id).toBeTruthy()
    expect(first.content_hash, '缺省 content_hash 时服务端应实测并返回真实 SHA-256').toBe(hash)
    expect(first.size).toBe(content.length)
    expect(first.mime_type, 'MIME 由服务端按内容识别').toBe('text/plain; charset=utf-8')
    expect(first.scene).toBe('')
    expect('status' in first).toBe(false)
    expect('storage_uri' in first).toBe(false)
    expect('multipart_upload_id' in first).toBe(false)

    // ② 传错 content_hash：作为预期值被比对，不匹配返回 HTTP 409 + content hash mismatch
    const wrongHash = sha256Hex('different-content')
    const form = new FormData()
    form.append('file', new Blob([new Uint8Array(content)]), `${fileName}-wrong`)
    form.append('content_hash', wrongHash)
    const wrongResp = await fetch(`${API_BASE}/v1/demo/files`, { method: 'POST', body: form })
    expect(wrongResp.status, '预期哈希与实际内容不一致应返回 409').toBe(409)
    const wrongBody = (await wrongResp.json()) as { code: number; msg: string }
    expect(wrongBody.code).not.toBe(0)
    expect(wrongBody.msg).toContain('content hash mismatch')

    // ③ 同内容再次上传（经 UI）：全局去重复用 Blob，但仍新建逻辑文件（新 file_id）
    await gotoFiles(page)
    const second = await uploadViaUI(page, fileName, content.toString())
    const secondID = second.data?.file_id
    expect(secondID, '同内容再次上传应返回新的 file_id').toBeTruthy()
    expect(secondID).not.toBe(first.file_id)
    expect(second.data?.content_hash).toBe(hash)
    uploadedFileIDs.push(secondID!)
    const served = await serveFile(secondID!)
    expect(served.status).toBe(200)
    expect(served.text).toBe(content.toString())
  })

  test('超大文件（9 MB）走上传任务分片上传：create → parts → 分片直传 → complete，内容与 content_hash 一致', async ({
    page,
    request,
  }) => {
    await gotoFiles(page)

    const fileName = `${FILE_PREFIX}-big-${Date.now()}.bin`
    const content = randomBytes(BIG_FILE_BYTES)
    const contentHash = sha256Buffer(content)

    // 记录所有分片 PUT 响应：既断言数量，也断言直传走的是同源地址（跨源预签名 host 会被 CORS 拦）
    const putResponses: import('@playwright/test').Response[] = []
    page.on('response', (response) => {
      if (response.request().method() !== 'PUT') return
      if (!new URL(response.url()).pathname.includes('/v1/demo/objects/')) return
      putResponses.push(response)
    })

    // 业务接口等待：POST /uploads、两片预签名 /uploads/{id}/parts、POST /uploads/{id}/complete
    const createRespPromise = page.waitForResponse((r) => {
      const path = new URL(r.url()).pathname
      return r.request().method() === 'POST' && path.endsWith('/v1/demo/uploads')
    })
    const part1RespPromise = page.waitForResponse((r) => isPresignPartResponse(r, 1))
    const part2RespPromise = page.waitForResponse((r) => isPresignPartResponse(r, 2))
    const completeRespPromise = page.waitForResponse((r) => {
      const path = new URL(r.url()).pathname
      return (
        r.request().method() === 'POST' &&
        /\/v1\/demo\/uploads\/[^/]+\/complete$/.test(path)
      )
    })

    await page.locator('input[type="file"]').setInputFiles({
      name: fileName,
      mimeType: 'application/octet-stream',
      buffer: content,
    })

    // ① 创建上传任务（uploadDetailResponse：upload_id/mode/status/expected_* 等）
    const createBody = (await (await createRespPromise).json()) as {
      code: number
      msg: string
      data?: {
        upload_id?: string
        file_id?: string
        mode?: string
        status?: string
        name?: string
        scene?: string
        expected_hash?: string
        expected_size?: number
        expires_at?: string
        completed_at?: string
      }
    }
    expect(createBody.code, `创建上传任务失败：${createBody.msg}`).toBe(0)
    const uploadID = createBody.data?.upload_id
    expect(uploadID, '创建上传任务必须返回 upload_id').toBeTruthy()
    expect(createBody.data?.file_id, '完成前不应有 file_id').toBeUndefined()
    expect(createBody.data?.mode).toBe('multipart')
    expect(createBody.data?.status).toBe('uploading')
    expect(createBody.data?.name).toBe(fileName)
    expect(createBody.data?.scene).toBe('demo')
    expect(createBody.data?.expected_hash).toBe(contentHash)
    expect(createBody.data?.expected_size).toBe(BIG_FILE_BYTES)
    expect(createBody.data?.expires_at).toBeTruthy()

    // ② 两片预签名：都返回可直传的 PUT 地址
    for (const [partNumber, respPromise] of [
      [1, part1RespPromise],
      [2, part2RespPromise],
    ] as const) {
      const body = (await (await respPromise).json()) as {
        code: number
        msg: string
        data?: { url?: string; method?: string }
      }
      expect(body.code, `第 ${partNumber} 片预签名失败：${body.msg}`).toBe(0)
      expect(body.data?.url, `第 ${partNumber} 片必须返回预签名 URL`).toBeTruthy()
      expect(body.data?.method).toBe('PUT')
    }

    // ③ 分片直传：9 MiB + 8 MiB 分片 = 两片，且必须经同源 /v1 代理（不能直连 8099）
    await expect.poll(() => putResponses.length, { timeout: 15_000 }).toBe(2)
    const origin = new URL(page.url()).origin
    for (const response of putResponses) {
      expect(response.status()).toBe(200)
      expect(
        new URL(response.url()).origin,
        '分片直传必须走同源 /v1 代理（跨源会被 CORS 预检拦截）',
      ).toBe(origin)
    }

    // ④ complete：返回 fileDetailResponse（无 status），服务端实测哈希/大小/场景
    const completeBody = (await (await completeRespPromise).json()) as UploadResp
    expect(completeBody.code, `合并分片失败：${completeBody.msg}`).toBe(0)
    const fileID = completeBody.data?.file_id
    expect(fileID, 'complete 必须返回 file_id').toBeTruthy()
    expect(completeBody.data?.content_hash).toBe(contentHash)
    expect(completeBody.data?.size).toBe(BIG_FILE_BYTES)
    expect(completeBody.data?.name).toBe(fileName)
    expect(completeBody.data?.scene).toBe('demo')
    expect('status' in (completeBody.data ?? {})).toBe(false)
    uploadedFileIDs.push(fileID!)

    // ⑤ 上传任务详情：完成后 status=completed、回填 file_id/completed_at
    const taskResp = await request.get(`${API_BASE}/v1/demo/uploads/${uploadID}`)
    expect(taskResp.status()).toBe(200)
    const taskBody = (await taskResp.json()) as {
      code: number
      data?: {
        upload_id?: string
        file_id?: string
        mode?: string
        status?: string
        completed_at?: string
      }
    }
    expect(taskBody.code).toBe(0)
    expect(taskBody.data?.upload_id).toBe(uploadID)
    expect(taskBody.data?.file_id).toBe(fileID)
    expect(taskBody.data?.mode).toBe('multipart')
    expect(taskBody.data?.status).toBe('completed')
    expect(taskBody.data?.completed_at).toBeTruthy()

    // UI：成功提示 + 文件信息面板（不再展示文件状态 Tag）；上传任务调试默认带入 upload_id
    await expect(page.getByText(/上传成功/).first()).toBeVisible()
    await expect(page.getByText('文件信息', { exact: true })).toBeVisible()
    await expect(page.getByText(fileName, { exact: true })).toBeVisible()
    await expect(page.getByPlaceholder('输入要查询的上传任务 ID')).toHaveValue(uploadID!)
    const [taskUIResp] = await Promise.all([
      page.waitForResponse(
        (r) =>
          r.request().method() === 'GET' &&
          new URL(r.url()).pathname.endsWith(`/v1/demo/uploads/${uploadID}`),
      ),
      page.getByRole('button', { name: '查询上传任务' }).click(),
    ])
    expect(taskUIResp.status()).toBe(200)
    await expect(page.getByText('上传任务信息', { exact: true })).toBeVisible()

    // 后端记录的 content_hash / size 必须与客户端增量摘要一致（摘要正确性护栏）
    const detailResp = await request.get(`${API_BASE}/v1/demo/files/${fileID}`)
    expect(detailResp.status()).toBe(200)
    const detail = (await detailResp.json()) as {
      code: number
      data?: { content_hash?: string; size?: number; scene?: string; status?: string }
    }
    expect(detail.code).toBe(0)
    expect(detail.data?.status, 'fileDetailResponse 不再返回 status').toBeUndefined()
    expect(detail.data?.scene).toBe('demo')
    expect(detail.data?.size).toBe(BIG_FILE_BYTES)
    expect(detail.data?.content_hash, 'content_hash 必须等于整个文件的 SHA-256').toBe(contentHash)

    // 合并后的对象字节必须与上传内容逐字节一致（分片顺序/拼接正确性）
    const served = await request.get(`${API_BASE}/v1/demo/files/${fileID}/serve`)
    expect(served.status()).toBe(200)
    const servedBytes = await served.body()
    expect(servedBytes.length).toBe(BIG_FILE_BYTES)
    expect(sha256Buffer(servedBytes)).toBe(contentHash)
  })

  test('分片直传失败：清理已创建的上传任务（abort）并提示错误', async ({ page, request }) => {
    await gotoFiles(page)

    const fileName = `${FILE_PREFIX}-abort-${Date.now()}.bin`
    // 只拦截对象直传端点的 PUT（模拟网络失败）；创建/预签名/abort 等业务接口不受影响
    await page.route('**/v1/demo/objects/**', (route) => route.abort('failed'))

    const createRespPromise = page.waitForResponse((r) => {
      const path = new URL(r.url()).pathname
      return r.request().method() === 'POST' && path.endsWith('/v1/demo/uploads')
    })
    const abortRespPromise = page.waitForResponse((r) => {
      const path = new URL(r.url()).pathname
      return r.request().method() === 'DELETE' && /\/v1\/demo\/uploads\/[^/]+$/.test(path)
    })

    await page.locator('input[type="file"]').setInputFiles({
      name: fileName,
      mimeType: 'application/octet-stream',
      buffer: randomBytes(BIG_FILE_BYTES),
    })

    // 直传失败前上传任务已创建，失败后必须以 DELETE /uploads/{uploadID} 取消（不留下半截分片）
    const createBody = (await (await createRespPromise).json()) as {
      code: number
      data?: { upload_id?: string; file_id?: string }
    }
    const uploadID = createBody.data?.upload_id
    expect(uploadID, '直传失败前应已创建上传任务').toBeTruthy()
    expect(createBody.data?.file_id, '直传失败时不应产生 file_id').toBeUndefined()

    await expect(page.locator('.ant-message-error')).toBeVisible()
    const abortResp = await abortRespPromise
    expect(abortResp.status()).toBe(200)
    expect(((await abortResp.json()) as { code: number }).code).toBe(0)
    // 失败不应展示文件信息面板
    await expect(page.getByText('文件信息', { exact: true })).toHaveCount(0)

    // 取消后任务状态为 aborted（任务行保留供审计）
    const taskResp = await request.get(`${API_BASE}/v1/demo/uploads/${uploadID}`)
    expect(taskResp.status()).toBe(200)
    const taskBody = (await taskResp.json()) as { code: number; data?: { status?: string } }
    expect(taskBody.code).toBe(0)
    expect(taskBody.data?.status).toBe('aborted')
  })
})
