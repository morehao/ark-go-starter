import axios, { type AxiosRequestConfig } from 'axios'
import type {
  AffectedResult,
  ApiResponse,
  AsyncCancelResult,
  AsyncStatsResult,
  AsyncTask,
  AsyncTaskListResult,
  AsyncTaskRunListResult,
  CronTask,
  CronTaskListResult,
  CronTaskRun,
  CronTaskRunListResult,
  DbCheck,
  DictIntegrityReport,
  DictItemListResult,
  DictTreeNode,
  DictType,
  DictTypeCreateReq,
  DictTypeListResult,
  DictTypeUpdateReq,
  FileDetail,
  ListPartsResp,
  PageQuery,
  PageResult,
  PresignURLResp,
  ProductCreateReq,
  ProductDetail,
  ProductPageListItem,
  ProductUpdateReq,
  Setting,
  SettingCreateReq,
  SettingListResult,
  SettingUpdateReq,
  StatusUpdateReq,
  UploadDetail,
} from '@ark-go-starter/types'

export const http = axios.create({
  baseURL: '/v1',
  timeout: 10000,
})

/** 取当前登录令牌；返回空值表示未登录（不注入 Authorization）。由宿主在 auth 层注入实现。 */
export type TokenProvider = () => string | null | undefined

/** 未认证（HTTP 401 或业务未认证码）回调；由宿主注入（如跳转 IAM 登录页）。 */
export type UnauthorizedHandler = () => void

let tokenProvider: TokenProvider | null = null
let unauthorizedHandler: UnauthorizedHandler | null = null

/**
 * 注册令牌提供者：request 拦截器据此注入 `Authorization: Bearer <token>`。
 * 传 null 解除注册。宿主（demo-web 的 auth 层）在登录态变化时调用。
 */
export function setTokenProvider(provider: TokenProvider | null): void {
  tokenProvider = provider
}

/** 注册未认证处理器：收到 401 时触发（通常跳转 IAM 登录页）。传 null 解除注册。 */
export function setUnauthorizedHandler(handler: UnauthorizedHandler | null): void {
  unauthorizedHandler = handler
}

http.interceptors.request.use((config) => {
  const token = tokenProvider?.()
  if (token && config.headers) {
    config.headers.Authorization = `Bearer ${token}`
  }
  return config
})

http.interceptors.response.use(
  (response) => {
    const body = response.data as ApiResponse
    if (body.code !== 0) {
      // 与后端鉴权一致：401 语义由宿主处理（跳登录），其余业务错误直接抛错
      if (response.status === 401) {
        unauthorizedHandler?.()
      }
      return Promise.reject(new Error(body.msg || `request failed, code=${body.code}`))
    }
    return body.data as unknown as typeof response
  },
  (error) => {
    // HTTP 层 401（中间件拒绝，非 body.code 路径）→ 触发未认证处理（跳 IAM 登录）
    if (error?.response?.status === 401) {
      unauthorizedHandler?.()
    }
    return Promise.reject(error)
  },
)

export async function request<T>(config: AxiosRequestConfig): Promise<T> {
  const response = await http.request<unknown, unknown>(config)
  return response as T
}

/** 后端列表分页参数：page + page_size（snake_case） */
interface BackendPageQuery {
  // 页码
  page?: number
  // 每页条数（后端下划线命名）
  page_size?: number
}

/** 把前端驼峰分页参数 { page, pageSize } 映射为后端 { page, page_size } */
function toPageQuery(params: PageQuery = {}): BackendPageQuery {
  const query: BackendPageQuery = {}
  if (params.page !== undefined) query.page = params.page
  if (params.pageSize !== undefined) query.page_size = params.pageSize
  return query
}

/** 合并分页参数与其它筛选参数（分页统一转成 page / page_size） */
function withPaging<T extends PageQuery>(params: T): Record<string, unknown> {
  const { page, pageSize, ...rest } = params
  return { ...rest, ...toPageQuery({ page, pageSize }) }
}

// ============================ 商品 Product ============================

/** 商品列表筛选参数：分页 + 名称（精确匹配）/ 分类 id */
export interface ProductListQuery extends PageQuery {
  // 商品名称（精确匹配，可选）
  name?: string
  // 分类 id（可选）
  categoryID?: number
}

/** 商品分页列表 GET /demo/products */
export function getProducts(params: ProductListQuery = {}) {
  return request<PageResult<ProductPageListItem>>({
    url: '/demo/products',
    method: 'get',
    params: withPaging(params),
  })
}

/** 商品详情 GET /demo/products/{productID} */
export function getProduct(id: number) {
  return request<ProductDetail>({
    url: `/demo/products/${id}`,
    method: 'get',
  })
}

/** 新建商品 POST /demo/products */
export function createProduct(body: ProductCreateReq) {
  return request<ProductDetail>({
    url: '/demo/products',
    method: 'post',
    data: body,
  })
}

/** 更新商品 PUT /demo/products/{productID} */
export function updateProduct(id: number, body: ProductUpdateReq) {
  return request<unknown>({
    url: `/demo/products/${id}`,
    method: 'put',
    data: body,
  })
}

/** 删除商品 DELETE /demo/products/{productID} */
export function deleteProduct(id: number) {
  return request<unknown>({
    url: `/demo/products/${id}`,
    method: 'delete',
  })
}

// ============================ 数据字典 Dict ============================

/** 字典类型分页列表 GET /demo/dict-types */
export function getDictTypes(params: PageQuery & { code?: string; status?: string } = {}) {
  return request<DictTypeListResult>({
    url: '/demo/dict-types',
    method: 'get',
    params: withPaging(params),
  })
}

/** 新建字典类型 POST /demo/dict-types */
export function createDictType(body: DictTypeCreateReq) {
  return request<DictType>({
    url: '/demo/dict-types',
    method: 'post',
    data: body,
  })
}

/** 更新字典类型 PUT /demo/dict-types/{id} */
export function updateDictType(id: string, body: DictTypeUpdateReq) {
  return request<unknown>({
    url: `/demo/dict-types/${id}`,
    method: 'put',
    data: body,
  })
}

/** 删除字典类型 DELETE /demo/dict-types/{id} */
export function deleteDictType(id: string) {
  return request<unknown>({
    url: `/demo/dict-types/${id}`,
    method: 'delete',
  })
}

/** 启停字典类型 PATCH /demo/dict-types/{id}/status */
export function updateDictTypeStatus(id: string, status: string) {
  return request<unknown>({
    url: `/demo/dict-types/${id}/status`,
    method: 'patch',
    data: { status } satisfies StatusUpdateReq,
  })
}

/** 字典项列表 GET /demo/dict-codes/{code}/items */
export function getDictItems(code: string, params: { includeDisabled?: boolean } = {}) {
  const query: Record<string, unknown> = {}
  if (params.includeDisabled !== undefined) query.include_disabled = params.includeDisabled
  return request<DictItemListResult>({
    url: `/demo/dict-codes/${code}/items`,
    method: 'get',
    params: query,
  })
}

/** 字典树完整性检查 GET /demo/dict-types/{id}/integrity-check（只报告结构性问题，不自动修复） */
export function checkDictTypeIntegrity(id: string) {
  return request<DictIntegrityReport>({
    url: `/demo/dict-types/${id}/integrity-check`,
    method: 'get',
  })
}

/** 字典项树 GET /demo/dict-codes/{code}/tree */
export function getDictTree(code: string, params: { includeDisabled?: boolean } = {}) {
  const query: Record<string, unknown> = {}
  if (params.includeDisabled !== undefined) query.include_disabled = params.includeDisabled
  return request<{ list: DictTreeNode[] }>({
    url: `/demo/dict-codes/${code}/tree`,
    method: 'get',
    params: query,
  })
}

// ============================ 配置中心 Setting ============================

/** 配置项分页列表 GET /demo/settings */
export function getSettings(
  params: PageQuery & { group?: string; key?: string; valueType?: string; status?: string } = {},
) {
  const { page, pageSize, valueType, ...rest } = params
  return request<SettingListResult>({
    url: '/demo/settings',
    method: 'get',
    params: { ...rest, ...(valueType !== undefined ? { value_type: valueType } : {}), ...toPageQuery({ page, pageSize }) },
  })
}

/** 新建配置项 POST /demo/settings */
export function createSetting(body: SettingCreateReq) {
  return request<Setting>({
    url: '/demo/settings',
    method: 'post',
    data: body,
  })
}

/** 更新配置项 PUT /demo/settings/{id} */
export function updateSetting(id: string, body: SettingUpdateReq) {
  return request<unknown>({
    url: `/demo/settings/${id}`,
    method: 'put',
    data: body,
  })
}

/** 删除配置项 DELETE /demo/settings/{id} */
/** 启停配置项 PATCH /demo/settings/{id}/status（golib ginsetting，只改状态，不动值/描述） */
export function updateSettingStatus(id: string, status: string) {
  return request<unknown>({
    url: `/demo/settings/${id}/status`,
    method: 'patch',
    data: { status } satisfies StatusUpdateReq,
  })
}

export function deleteSetting(id: string) {
  return request<unknown>({
    url: `/demo/settings/${id}`,
    method: 'delete',
  })
}

// ============================ 定时任务 Cron ============================

/** 定时任务分页列表 GET /demo/cron-tasks */
export function getCronTasks(
  params: PageQuery & { taskType?: string; status?: string; bizType?: string; bizID?: string } = {},
) {
  const { page, pageSize, taskType, bizType, bizID, ...rest } = params
  return request<CronTaskListResult>({
    url: '/demo/cron-tasks',
    method: 'get',
    params: {
      ...rest,
      ...(taskType !== undefined ? { task_type: taskType } : {}),
      ...(bizType !== undefined ? { biz_type: bizType } : {}),
      ...(bizID !== undefined ? { biz_id: bizID } : {}),
      ...toPageQuery({ page, pageSize }),
    },
  })
}

/** 定时任务详情 GET /demo/cron-tasks/{id} */
export function getCronTask(id: string) {
  return request<CronTask>({
    url: `/demo/cron-tasks/${id}`,
    method: 'get',
  })
}

/** 启停定时任务 PATCH /demo/cron-tasks/{id}/status */
export function updateCronTaskStatus(id: string, status: string) {
  return request<unknown>({
    url: `/demo/cron-tasks/${id}/status`,
    method: 'patch',
    data: { status } satisfies StatusUpdateReq,
  })
}

/** 删除定时任务 DELETE /demo/cron-tasks/{id} */
export function deleteCronTask(id: string) {
  return request<unknown>({
    url: `/demo/cron-tasks/${id}`,
    method: 'delete',
  })
}

/** 定时任务运行记录分页列表 GET /demo/cron-tasks/{id}/runs */
export function getCronTaskRuns(id: string, params: PageQuery & { status?: string } = {}) {
  return request<CronTaskRunListResult>({
    url: `/demo/cron-tasks/${id}/runs`,
    method: 'get',
    params: withPaging(params),
  })
}

/** 定时任务运行记录详情 GET /demo/cron-runs/{id} */
export function getCronRun(id: string) {
  return request<CronTaskRun>({
    url: `/demo/cron-runs/${id}`,
    method: 'get',
  })
}

/**
 * 标记某任务的陈旧 running 运行记录为 failed POST /demo/cron-tasks/{id}/runs/mark-stale。
 *
 * 契约（golib v1.34.1 gincron）：body 为 `{ cutoff_seconds }`（必填且 > 0），
 * 语义是「start_at 早于 now-cutoff 且仍为 running 的记录视为陈旧」。
 */
export function markStaleCronTaskRuns(id: string, cutoffSeconds: number) {
  return request<AffectedResult>({
    url: `/demo/cron-tasks/${id}/runs/mark-stale`,
    method: 'post',
    data: { cutoff_seconds: cutoffSeconds } satisfies { cutoff_seconds: number },
  })
}

/**
 * 清理某任务 before 之前的运行记录 DELETE /demo/cron-tasks/{id}/runs。
 *
 * 注意：不是 query 参数 `?before=`，golib 契约要求 JSON body `{ before_unix }`（unix 秒，必填且 > 0），
 * 缺失时后端返回 "invalid request: ..." 绑定错误。
 */
export function cleanupCronTaskRuns(id: string, beforeUnix: number) {
  return request<AffectedResult>({
    url: `/demo/cron-tasks/${id}/runs`,
    method: 'delete',
    data: { before_unix: beforeUnix } satisfies { before_unix: number },
  })
}

// ============================ 异步任务 Async（任务中心） ============================
// golib task/gasync 任务中心（ginasync）：任务是有状态个体实例，资源式端点 /asyncTasks。

/** 任务分页列表 GET /demo/asyncTasks */
export function getAsyncTasks(
  params: PageQuery & { type?: string; status?: string; biz_type?: string; biz_id?: string } = {},
) {
  return request<AsyncTaskListResult>({
    url: '/demo/asyncTasks',
    method: 'get',
    params: withPaging(params),
  })
}

/** 任务详情 GET /demo/asyncTasks/{id} */
export function getAsyncTask(id: string) {
  return request<AsyncTask>({
    url: `/demo/asyncTasks/${id}`,
    method: 'get',
  })
}

/** 任务尝试记录分页列表 GET /demo/asyncTasks/{id}/runs */
export function getAsyncTaskRuns(
  id: string,
  params: PageQuery & { status?: string; failure?: string; generation?: number } = {},
) {
  return request<AsyncTaskRunListResult>({
    url: `/demo/asyncTasks/${id}/runs`,
    method: 'get',
    params: withPaging(params),
  })
}

/** 取消任务 POST /demo/asyncTasks/{id}/cancel（仅 pending/running 可取消，终态幂等返回 false） */
export function cancelAsyncTask(id: string) {
  return request<AsyncCancelResult>({
    url: `/demo/asyncTasks/${id}/cancel`,
    method: 'post',
  })
}

/** 重放任务 POST /demo/asyncTasks/{id}/replay（仅终态可重放，非终态返回 409） */
export function replayAsyncTask(id: string) {
  return request<AsyncTask>({
    url: `/demo/asyncTasks/${id}/replay`,
    method: 'post',
  })
}

/** 任务统计 GET /demo/asyncTasks/-/stats */
export function getAsyncStats() {
  return request<AsyncStatsResult>({
    url: '/demo/asyncTasks/-/stats',
    method: 'get',
  })
}

// ============================ 文件上传 Files ============================

/**
 * 上传单个文件 POST /demo/files（multipart，字段 file / content_hash 可选）。
 *
 * golib v1.43.7 起 content_hash 只是可选的预期值：服务端会读取并校验实际内容，
 * 以实测内容计算权威的 SHA-256 / size / MIME，并返回 fileDetailResponse。
 * 传入的 content_hash 若与实际内容不一致会被拒绝（HTTP 409 + content hash mismatch）；
 * 不传时服务端同样会完整计算并保存内容哈希。
 *
 * 单独放宽超时（全局 10s 对大文件不够）：上传超时会让浏览器中断请求，
 * 后端可能已落盘但前端拿不到结果，形成"看起来失败、实际成功"的脏状态。
 */
export function uploadFile(file: File, expectedHash?: string) {
  const form = new FormData()
  form.append('file', file)
  if (expectedHash) form.append('content_hash', expectedHash)
  return request<FileDetail>({
    url: '/demo/files',
    method: 'post',
    data: form,
    timeout: 120000,
    // Content-Type 交给浏览器自动生成（含 multipart boundary），此处不手动设置
  })
}

/** 文件详情 GET /demo/files/{id}（fileDetailResponse：content_hash/name/scene/size/mime_type/时间） */
export function getFileDetail(id: string) {
  return request<FileDetail>({
    url: `/demo/files/${id}`,
    method: 'get',
  })
}

/** 文件详情 GET /demo/files/{id}（getFileDetail 的别名，保留旧调用点） */
export function getFile(id: string) {
  return getFileDetail(id)
}

// ---------------------------- serve / redirect URL 拼装 ----------------------------
//
// 这几条不是业务 JSON 接口，而是「浏览器直接导航/下载」的端点（serve 直出文件流、redirect 302 跳转）。
// 因此不做 axios 请求，只拼出同源相对路径交给 <a download> / window.open。
// golib v1.43.7 起只保留路径形式（按文件 ID）；query 形式的 /files/serve|redirect 已删除。

/** serve 直出（路径参数） URL：GET /demo/files/{id}/serve（仅 local 驱动有效） */
export function serveFileURL(id: string): string {
  return `/v1/demo/files/${id}/serve`
}

/** redirect 302（路径参数） URL：GET /demo/files/{id}/redirect */
export function redirectFileURL(id: string): string {
  return `/v1/demo/files/${id}/redirect`
}

/** 删除文件 DELETE /demo/files/{id} */
export function deleteFile(id: string) {
  return request<unknown>({
    url: `/demo/files/${id}`,
    method: 'delete',
  })
}

/** 获取下载地址 POST /demo/files/{id}/presign-url */
export function presignDownload(id: string) {
  return request<PresignURLResp>({
    url: `/demo/files/${id}/presign-url`,
    method: 'post',
  })
}

// ---------------------------- 上传任务（multipart / presigned） ----------------------------
//
// 契约来源：golib biz/gserver/ginupload router.go 的 /uploads 资源。
// 流程：创建上传任务（multipart / presigned）→ 逐片取预签名地址直传（或 presigned 一次性直传）→ complete；
// 失败用 abort 清理。上传任务的路径参数是 upload_id（不再是 file_id）；file_id 完成后由响应/任务详情返回。
// expected_hash / expected_size 均为可选预期值：服务端在 complete 时回读实测并比对。

/** 上传任务创建请求体（POST /demo/uploads） */
export interface UploadCreateReq {
  // 上传模式：multipart（分片）/ presigned（预签名直传）
  mode: 'multipart' | 'presigned'
  // 文件名
  name: string
  // 业务场景（可选）
  scene?: string
  // 整个文件的 SHA-256（小写 hex，可选预期值；服务端 complete 时与实际内容比对）
  expected_hash?: string
  // 文件大小（字节，可选预期值；complete 时与实际大小对账，不一致报 size mismatch）
  expected_size?: number
}

/** 单个分片信息：complete 时回传，etag 来自分片 PUT 的响应 */
export interface MultipartPart {
  // 分片编号，从 1 开始；complete 时必须严格升序且不重复
  part_number: number
  // 分片内容 ETag（local 驱动为内容 MD5，S3 为上传响应 ETag），用分片 PUT 的返回值
  etag: string
}

/** 创建上传任务 POST /demo/uploads */
export function createUpload(req: UploadCreateReq) {
  return request<UploadDetail>({
    url: '/demo/uploads',
    method: 'post',
    data: req,
  })
}

/** 查询上传任务详情 GET /demo/uploads/{uploadID} */
export function getUploadDetail(uploadID: string) {
  return request<UploadDetail>({
    url: `/demo/uploads/${uploadID}`,
    method: 'get',
  })
}

/**
 * 获取预签名直传地址 POST /demo/uploads/{uploadID}/presign-url（仅 presigned 模式任务）。
 *
 * 返回的 url/method/headers 必须原样使用；直传完成后调用 completeUpload 完成登记。
 */
export function presignUploadPut(uploadID: string) {
  return request<PresignURLResp>({
    url: `/demo/uploads/${uploadID}/presign-url`,
    method: 'post',
  })
}

/**
 * 获取单个分片的预签名上传地址 POST /demo/uploads/{uploadID}/parts（仅 multipart 模式任务）。
 *
 * 返回的 url/method/headers 必须原样使用：headers 是签名覆盖的头（S3 场景下漏发
 * 会得到 SignatureDoesNotMatch）。本地驱动的 url 是配置项 base_url 拼出的后端绝对
 * 地址，浏览器跨源直传会被 CORS 预检拦下；demo-web 侧会把它改写成同源相对路径再
 * PUT（见 pages/Files/multipart.ts 的 toSameOriginURL 说明）。
 */
export function presignUploadPart(uploadID: string, partNumber: number) {
  return request<PresignURLResp>({
    url: `/demo/uploads/${uploadID}/parts`,
    method: 'post',
    data: { part_number: partNumber },
  })
}

/**
 * 列举上传任务已上传分片 GET /demo/uploads/{uploadID}/parts（仅 multipart 模式任务）。
 * maxParts / partNumberMarker 为可选分页参数（后端 snake_case）。
 */
export function listUploadParts(
  uploadID: string,
  params: { maxParts?: number; partNumberMarker?: number } = {},
) {
  const query: Record<string, unknown> = {}
  if (params.maxParts !== undefined) query.max_parts = params.maxParts
  if (params.partNumberMarker !== undefined) query.part_number_marker = params.partNumberMarker
  return request<ListPartsResp>({
    url: `/demo/uploads/${uploadID}/parts`,
    method: 'get',
    params: query,
  })
}

/**
 * 完成上传任务 POST /demo/uploads/{uploadID}/complete。
 * multipart 模式按 parts 顺序合并；presigned 模式无需 parts（发送空对象）。
 * 返回最终文件详情（fileDetailResponse）。
 */
export function completeUpload(uploadID: string, parts?: MultipartPart[]) {
  return request<FileDetail>({
    url: `/demo/uploads/${uploadID}/complete`,
    method: 'post',
    data: parts ? { parts } : {},
    // 服务端要把所有分片合并成最终对象并回读校验，超大文件耗时可能超过全局 10s 超时
    timeout: 120000,
  })
}

/**
 * 取消上传任务 DELETE /demo/uploads/{uploadID}。
 * 仅在上传失败/用户取消时调用；complete 成功后再 abort 会因任务非 uploading 报错。
 */
export function abortUpload(uploadID: string) {
  return request<unknown>({
    url: `/demo/uploads/${uploadID}`,
    method: 'delete',
  })
}

// ============================ 健康检查 Health ============================

/** 健康检查 GET /demo/health，返回各依赖连通性 */
export function getHealth() {
  return request<DbCheck>({
    url: '/demo/health',
    method: 'get',
  })
}
