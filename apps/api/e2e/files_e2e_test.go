//go:build e2e

package e2e

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fileDetailResp 是文件详情契约（对齐 ginupload.fileDetailResponse）。
//
// golib v1.43.7 起不再返回 status / multipart_upload_id / storage_uri，新增 scene。
type fileDetailResp struct {
	FileID      string `json:"file_id"`
	ContentHash string `json:"content_hash"`
	Name        string `json:"name"`
	Scene       string `json:"scene"`
	Size        int64  `json:"size"`
	MimeType    string `json:"mime_type"`
	CreatedAt   string `json:"created_at"`
	UpdatedAt   string `json:"updated_at"`
}

// uploadDetailResp 是上传任务详情契约（对齐 ginupload.uploadDetailResponse）。
type uploadDetailResp struct {
	UploadID     string `json:"upload_id"`
	FileID       string `json:"file_id"`
	Mode         string `json:"mode"`
	Status       string `json:"status"`
	Name         string `json:"name"`
	Scene        string `json:"scene"`
	ExpectedHash string `json:"expected_hash"`
	ExpectedSize *int64 `json:"expected_size"`
	ExpiresAt    string `json:"expires_at"`
	CompletedAt  string `json:"completed_at"`
}

// presignResp 是预签名 URL 响应（headers 是签名覆盖的头，必须原样发送）。
type presignResp struct {
	URL       string      `json:"url"`
	Method    string      `json:"method"`
	Headers   http.Header `json:"headers"`
	ExpiresIn int         `json:"expires_in"`
}

// fileUploadTaskPart 是分片信息（complete 时回传的 part_number + etag）。
type fileUploadTaskPart struct {
	PartNumber int    `json:"part_number"`
	ETag       string `json:"etag"`
}

// listPartsResp 对齐 ginupload.listPartsResponse。
type listPartsResp struct {
	Parts                []fileUploadTaskPart `json:"parts"`
	IsTruncated          bool                 `json:"is_truncated"`
	NextPartNumberMarker int32                `json:"next_part_number_marker"`
}

// deleteFileRowsByHash 物理清理某内容哈希对应的全部文件/上传任务/blob（测试兜底，不经过接口）。
//
// 顺序：core_file_upload（引用 file_id）→ core_file（逻辑文件）→ core_file_blob（全局内容）。
func deleteFileRowsByHash(t *testing.T, contentHash string) {
	t.Helper()
	dbExec(t, `DELETE FROM core_file_upload WHERE file_id IN (SELECT id FROM core_file WHERE blob_id IN (SELECT id FROM core_file_blob WHERE content_hash = ?))`, contentHash)
	dbExec(t, `DELETE FROM core_file WHERE blob_id IN (SELECT id FROM core_file_blob WHERE content_hash = ?)`, contentHash)
	dbExec(t, `DELETE FROM core_file_blob WHERE content_hash = ?`, contentHash)
}

// cleanupUploadAndFile 清理上传任务行 + 对应文件/blob（测试兜底）。
func cleanupUploadAndFile(t *testing.T, uploadID, contentHash string) {
	t.Helper()
	if uploadID != "" {
		dbExec(t, `DELETE FROM core_file_upload WHERE id = ?`, uploadID)
	}
	deleteFileRowsByHash(t, contentHash)
}

// uploadE2EFile 上传一份 e2e 文件并注册清理（先走接口删除，再兜底清库/库记录），返回文件名与哈希。
func uploadE2EFile(t *testing.T, baseURL, tag string, content []byte) (fileID, fileName, contentHash string) {
	t.Helper()
	fileName = tag + ".txt"
	contentHash = sha256Hex(content)

	resp := doMultipartUpload(t, baseURL, "/v1/demo/files",
		map[string]string{"content_hash": contentHash}, "file", fileName, content)
	require.Equal(t, 0, resp.Code, "upload file failed: %s", resp.Msg)

	var detail fileDetailResp
	require.NoError(t, json.Unmarshal(resp.Data, &detail))
	require.NotEmpty(t, detail.FileID)

	// 清理只走直连库：t.Cleanup 在用例返回（含 defer shutdown 关闭服务）之后才执行，
	// 此时再发 HTTP 请求会打到已关闭的端口。需要回收存储对象的用例在用例体内显式调 DELETE 接口。
	t.Cleanup(func() {
		deleteFileRowsByHash(t, contentHash)
	})
	return detail.FileID, fileName, contentHash
}

// createUploadTask 创建上传任务并注册清理，返回任务详情。
func createUploadTask(t *testing.T, baseURL, name, scene, mode string, content []byte) uploadDetailResp {
	t.Helper()
	contentHash := sha256Hex(content)
	body := map[string]any{
		"mode":          mode,
		"name":          name,
		"scene":         scene,
		"expected_hash": contentHash,
		"expected_size": len(content),
	}
	resp := doJSON(t, baseURL, http.MethodPost, "/v1/demo/uploads", nil, body)
	require.Equal(t, 0, resp.Code, resp.Msg)
	var task uploadDetailResp
	require.NoError(t, json.Unmarshal(resp.Data, &task))
	require.NotEmpty(t, task.UploadID)
	t.Cleanup(func() {
		cleanupUploadAndFile(t, task.UploadID, contentHash)
	})
	return task
}

// doPresignedPut 向预签名 PUT 地址发请求。
//
// 本地存储的 base_url 在配置里固定为 8099，而 e2e 服务监听随机端口，因此只替换
// scheme+host，path/query（含签名 token）保持原样，保证验证的是真实签名而不是绕过。
func doPresignedPut(t *testing.T, baseURL string, presigned presignResp, body []byte) (int, apiResp, http.Header) {
	t.Helper()
	parsed, err := url.Parse(presigned.URL)
	require.NoError(t, err, "presigned url invalid: %s", presigned.URL)
	base, err := url.Parse(baseURL)
	require.NoError(t, err)
	target := base.Scheme + "://" + base.Host + parsed.Path + "?" + parsed.RawQuery

	method := presigned.Method
	if method == "" {
		method = http.MethodPut
	}
	req, err := http.NewRequestWithContext(t.Context(), method, target, bytes.NewReader(body))
	require.NoError(t, err)
	for name, values := range presigned.Headers {
		for _, v := range values {
			req.Header.Add(name, v)
		}
	}
	resp, err := httpClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	rawBody, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	var out apiResp
	_ = json.Unmarshal(rawBody, &out)
	return resp.StatusCode, out, resp.Header
}

// TestFileFlowOverHTTP 覆盖文件服务完整链路：
// 上传（content_hash 作为预期值）→ 详情(fileDetailResponse) → serve 内容一致 → presign-url → redirect →
// 已删除旧端点不可用 → 删除（软删，幂等）→ 删除后详情失败、DB 行与 blob 仍保留。
func TestFileFlowOverHTTP(t *testing.T) {
	baseURL, shutdown := startServer(t)
	defer shutdown()

	tag := uniqueTag()
	content := []byte("e2e-file-content-" + tag)
	fileID, fileName, contentHash := uploadE2EFile(t, baseURL, tag, content)

	// 1) 详情：新契约字段齐全，旧 status/storage_uri/multipart_upload_id 不再返回。
	detailResp := doJSON(t, baseURL, http.MethodGet, "/v1/demo/files/"+fileID, nil, nil)
	require.Equal(t, 0, detailResp.Code, detailResp.Msg)
	var detail fileDetailResp
	require.NoError(t, json.Unmarshal(detailResp.Data, &detail))
	assert.Equal(t, fileID, detail.FileID)
	assert.Equal(t, contentHash, detail.ContentHash)
	assert.EqualValues(t, len(content), detail.Size)
	assert.Equal(t, fileName, detail.Name)
	assert.Empty(t, detail.Scene, "ginupload POST /files 不接受 scene，普通上传场景为空")
	assert.NotEmpty(t, detail.MimeType)
	assert.NotEmpty(t, detail.CreatedAt)
	assert.NotEmpty(t, detail.UpdatedAt)
	rawDetail := string(detailResp.Data)
	assert.NotContains(t, rawDetail, `"status"`, "fileDetailResponse 已删除 status")
	assert.NotContains(t, rawDetail, `"storage_uri"`, "fileDetailResponse 已删除 storage_uri")
	assert.NotContains(t, rawDetail, `"multipart_upload_id"`, "fileDetailResponse 已删除 multipart_upload_id")

	// 2) serve：直接输出文件内容，字节与上传一致。
	serveStatus, serveHeader, serveBody := doRaw(t, baseURL, http.MethodGet, "/v1/demo/files/"+fileID+"/serve", nil, nil)
	require.Equal(t, http.StatusOK, serveStatus, "serve 应直接返回 200")
	assert.Equal(t, content, serveBody, "serve 返回内容应与上传一致")
	assert.Contains(t, serveHeader.Get("Content-Disposition"), fileName)

	// 3) presign-url：拿到带签名的下载地址。
	presignHTTP := doJSON(t, baseURL, http.MethodPost, "/v1/demo/files/"+fileID+"/presign-url", nil, nil)
	require.Equal(t, 0, presignHTTP.Code, presignHTTP.Msg)
	var presigned presignResp
	require.NoError(t, json.Unmarshal(presignHTTP.Data, &presigned))
	assert.NotEmpty(t, presigned.URL)
	assert.Equal(t, http.MethodGet, presigned.Method)
	assert.Contains(t, presigned.URL, "token=")
	assert.Contains(t, presigned.URL, "/demo/")
	assert.Greater(t, presigned.ExpiresIn, 0)

	// 4) redirect：302 + Location 指向预签名地址（不跟随重定向）。
	redirectStatus, redirectHeader, _ := doRawNoRedirect(t, baseURL, http.MethodGet, "/v1/demo/files/"+fileID+"/redirect", nil, nil)
	require.Equal(t, http.StatusFound, redirectStatus, "redirect 应返回 302")
	location := redirectHeader.Get("Location")
	assert.NotEmpty(t, location)
	assert.Contains(t, location, "token=", "Location 应是带签名的下载地址")

	// 5) 旧端点 POST /files/exists-by-hash 已删除（NoRoute → 404）。
	status, existsResp, rawBody := doJSONStatus(t, baseURL, http.MethodPost, "/v1/demo/files/exists-by-hash", nil,
		map[string]any{"content_hash": contentHash})
	// 该路径仍匹配 GET/DELETE /files/:id（id=exists-by-hash），POST 命中 405；路由本身已不可用。
	assert.Contains(t, []int{http.StatusNotFound, http.StatusMethodNotAllowed}, status, "body: %s", string(rawBody))
	assert.NotEqual(t, 0, existsResp.Code)

	// 6) 旧 query 形式 /files/serve?file_id= 与 /files/redirect?file_id= 已删除：
	//    路径会落到 GET /files/:id（id 为 "serve"/"redirect"），返回 file not found 业务错误，
	//    不再直出内容或 302。
	serveQuery := doJSON(t, baseURL, http.MethodGet, "/v1/demo/files/serve?file_id="+url.QueryEscape(fileID), nil, nil)
	assert.NotEqual(t, 0, serveQuery.Code, "query 形式 serve 不应再直出内容")
	assert.Contains(t, serveQuery.Msg, "file not found")
	redirectQuery := doJSON(t, baseURL, http.MethodGet, "/v1/demo/files/redirect?file_id="+url.QueryEscape(fileID), nil, nil)
	assert.NotEqual(t, 0, redirectQuery.Code, "query 形式 redirect 不应再 302")

	// 7) 删除：软删除语义——File 被软删，Blob/物理对象保留；DELETE 幂等。
	require.Equal(t, 0, doJSON(t, baseURL, http.MethodDelete, "/v1/demo/files/"+fileID, nil, nil).Code)
	require.Equal(t, 0, doJSON(t, baseURL, http.MethodDelete, "/v1/demo/files/"+fileID, nil, nil).Code,
		"DELETE 应对不存在/已删除文件幂等返回成功")
	detailAfterDelete := doError(t, baseURL, http.MethodGet, "/v1/demo/files/"+fileID, nil, nil)
	assert.NotEqual(t, 0, detailAfterDelete.Code, "已删除文件的详情应返回业务错误")
	assert.EqualValues(t, 1, dbCount(t, `SELECT count(*) FROM core_file WHERE id = ? AND deleted_at IS NOT NULL`, fileID),
		"File 应保留为软删除记录")
	assert.EqualValues(t, 1, dbCount(t, `SELECT count(*) FROM core_file_blob WHERE content_hash = ?`, contentHash),
		"Delete 仅软删 File，不再回收 Blob/物理对象")
}

// TestFileContentHashOptionalAndDedup 覆盖 v1.43.7 的 content_hash 语义：
// 缺省时上传成功且服务端回读计算权威哈希；错误预期哈希返回 409；同内容重复上传复用 Blob 并新建逻辑 File。
func TestFileContentHashOptionalAndDedup(t *testing.T) {
	baseURL, shutdown := startServer(t)
	defer shutdown()

	tag := uniqueTag()
	content := []byte("e2e-optional-hash-" + tag)
	contentHash := sha256Hex(content)

	// 1) 不传 content_hash：仍可上传，服务端实测计算并返回真实 SHA-256 / size / MIME。
	resp := doMultipartUpload(t, baseURL, "/v1/demo/files", nil, "file", tag+"-nohash.txt", content)
	require.Equal(t, 0, resp.Code, "缺省 content_hash 应可上传: %s", resp.Msg)
	var first fileDetailResp
	require.NoError(t, json.Unmarshal(resp.Data, &first))
	require.NotEmpty(t, first.FileID)
	assert.Equal(t, contentHash, first.ContentHash, "服务端应回读计算权威 SHA-256")
	assert.EqualValues(t, len(content), first.Size)
	assert.Equal(t, tag+"-nohash.txt", first.Name)
	assert.Equal(t, "text/plain; charset=utf-8", first.MimeType, "MIME 由服务端按内容识别")
	t.Cleanup(func() { deleteFileRowsByHash(t, contentHash) })

	// 2) 错误 content_hash 预期值：HTTP 409 + content hash mismatch。
	wrongHash := sha256Hex([]byte("different-content-" + tag))
	status, wrongResp := doMultipartUploadStatus(t, baseURL, "/v1/demo/files",
		map[string]string{"content_hash": wrongHash}, "file", tag+"-wrong.txt", content)
	assert.Equal(t, http.StatusConflict, status, "预期哈希不一致应返回 409: %s", wrongResp.Msg)
	assert.NotEqual(t, 0, wrongResp.Code)
	assert.Contains(t, wrongResp.Msg, "content hash mismatch")

	// 3) 同内容再次上传：新 file_id、共享同一 core_file_blob（全局去重，不重复存内容）。
	dupResp := doMultipartUpload(t, baseURL, "/v1/demo/files",
		map[string]string{"content_hash": contentHash}, "file", tag+"-dup.txt", content)
	require.Equal(t, 0, dupResp.Code, "同内容重复上传应成功（新建逻辑文件、共享 blob）: %s", dupResp.Msg)
	var dup fileDetailResp
	require.NoError(t, json.Unmarshal(dupResp.Data, &dup))
	require.NotEmpty(t, dup.FileID)
	assert.NotEqual(t, first.FileID, dup.FileID, "重复上传应创建新的逻辑文件 ID")
	assert.Equal(t, contentHash, dup.ContentHash)

	// 4) 库里断言：同 content_hash 只保留 1 条 Blob，2 条逻辑 File。
	assert.EqualValues(t, 1, dbCount(t, `SELECT count(*) FROM core_file_blob WHERE content_hash = ?`, contentHash))
	assert.EqualValues(t, 2, dbCount(t, `SELECT count(*) FROM core_file WHERE blob_id IN (SELECT id FROM core_file_blob WHERE content_hash = ?)`, contentHash))

	// 用例体内显式删除（软删），cleanup 兜底清库。
	require.Equal(t, 0, doJSON(t, baseURL, http.MethodDelete, "/v1/demo/files/"+first.FileID, nil, nil).Code)
	require.Equal(t, 0, doJSON(t, baseURL, http.MethodDelete, "/v1/demo/files/"+dup.FileID, nil, nil).Code)
}

// TestFileUploadTaskMultipart 覆盖 multipart 上传任务全链路：
// POST /uploads（uploadDetailResponse）→ GET /uploads/{id} → POST parts 预签名 → PUT 分片 →
// GET parts 列举 → POST complete（fileDetailResponse）→ 任务完成态 → 详情/serve 对账 → complete 后分片会话清理。
func TestFileUploadTaskMultipart(t *testing.T) {
	baseURL, shutdown := startServer(t)
	defer shutdown()

	tag := uniqueTag()
	name := tag + ".bin"
	// 9 MiB 内容 + 8 MiB 分片 = 两片（最小分片约束与页面阈值一致）。
	content := bytes.Repeat([]byte("0123456789abcdef"), (9*1024*1024+15)/16)[:9*1024*1024]
	contentHash := sha256Hex(content)

	// 1) 创建上传任务：uploadDetailResponse 字段齐全，完成前无 file_id。
	task := createUploadTask(t, baseURL, name, "e2e-task", "multipart", content)
	assert.Empty(t, task.FileID, "完成前不应有 file_id")
	assert.Equal(t, "multipart", task.Mode)
	assert.Equal(t, "uploading", task.Status)
	assert.Equal(t, name, task.Name)
	assert.Equal(t, "e2e-task", task.Scene)
	assert.Equal(t, contentHash, task.ExpectedHash)
	require.NotNil(t, task.ExpectedSize)
	assert.EqualValues(t, len(content), *task.ExpectedSize)
	assert.NotEmpty(t, task.ExpiresAt)
	assert.Empty(t, task.CompletedAt)
	rawTask := doJSON(t, baseURL, http.MethodGet, "/v1/demo/uploads/"+task.UploadID, nil, nil)
	var fetched uploadDetailResp
	require.NoError(t, json.Unmarshal(rawTask.Data, &fetched))
	assert.Equal(t, task.UploadID, fetched.UploadID)
	assert.Equal(t, "uploading", fetched.Status)

	// 2) 逐片取预签名并直传（8 MiB 分片 → 两片），complete 前回传 part_number + etag。
	const partSize = 8 * 1024 * 1024
	partsTotal := (len(content) + partSize - 1) / partSize
	require.Equal(t, 2, partsTotal)
	parts := make([]fileUploadTaskPart, 0, partsTotal)
	for i := 0; i < partsTotal; i++ {
		presignHTTP := doJSON(t, baseURL, http.MethodPost, "/v1/demo/uploads/"+task.UploadID+"/parts", nil,
			map[string]any{"part_number": i + 1})
		require.Equal(t, 0, presignHTTP.Code, presignHTTP.Msg)
		var presigned presignResp
		require.NoError(t, json.Unmarshal(presignHTTP.Data, &presigned))
		require.NotEmpty(t, presigned.URL)
		assert.Equal(t, http.MethodPut, presigned.Method)

		start := i * partSize
		end := start + partSize
		if end > len(content) {
			end = len(content)
		}
		putStatus, putResp, putHeader := doPresignedPut(t, baseURL, presigned, content[start:end])
		require.Equal(t, http.StatusOK, putStatus, "分片 PUT 应成功: code=%d msg=%s", putResp.Code, putResp.Msg)
		require.Equal(t, 0, putResp.Code, putResp.Msg)
		var part fileUploadTaskPart
		require.NoError(t, json.Unmarshal(putResp.Data, &part), "分片 PUT 响应应含 part_number/etag")
		if part.ETag == "" {
			part.ETag = strings.Trim(putHeader.Get("Etag"), `"`)
		}
		assert.Equal(t, i+1, part.PartNumber)
		require.NotEmpty(t, part.ETag, "分片 PUT 必须返回 etag")
		parts = append(parts, part)
	}

	// 3) 列举已上传分片（GET /uploads/{uploadID}/parts）：分片数与编号/etag 一致。
	listHTTP := doJSON(t, baseURL, http.MethodGet, "/v1/demo/uploads/"+task.UploadID+"/parts?max_parts=100", nil, nil)
	require.Equal(t, 0, listHTTP.Code, listHTTP.Msg)
	var listed listPartsResp
	require.NoError(t, json.Unmarshal(listHTTP.Data, &listed))
	require.Len(t, listed.Parts, partsTotal)
	for i, p := range listed.Parts {
		assert.Equal(t, parts[i].PartNumber, p.PartNumber)
		assert.Equal(t, parts[i].ETag, p.ETag)
	}
	assert.False(t, listed.IsTruncated)

	// 4) 完成上传任务：返回 fileDetailResponse（无 status/storage_uri/multipart_upload_id）。
	completeHTTP := doJSON(t, baseURL, http.MethodPost, "/v1/demo/uploads/"+task.UploadID+"/complete", nil,
		map[string]any{"parts": parts})
	require.Equal(t, 0, completeHTTP.Code, completeHTTP.Msg)
	var file fileDetailResp
	require.NoError(t, json.Unmarshal(completeHTTP.Data, &file))
	require.NotEmpty(t, file.FileID)
	assert.Equal(t, contentHash, file.ContentHash, "完整内容 SHA-256 必须与客户端一致")
	assert.EqualValues(t, len(content), file.Size)
	assert.Equal(t, name, file.Name)
	assert.Equal(t, "e2e-task", file.Scene)
	assert.NotEmpty(t, file.MimeType)
	assert.NotEmpty(t, file.CreatedAt)
	assert.NotEmpty(t, file.UpdatedAt)
	rawFile := string(completeHTTP.Data)
	assert.NotContains(t, rawFile, `"status"`)
	assert.NotContains(t, rawFile, `"storage_uri"`)
	assert.NotContains(t, rawFile, `"multipart_upload_id"`)

	// 5) 上传任务详情：完成后 status=completed、回填 file_id/completed_at。
	doneHTTP := doJSON(t, baseURL, http.MethodGet, "/v1/demo/uploads/"+task.UploadID, nil, nil)
	require.Equal(t, 0, doneHTTP.Code, doneHTTP.Msg)
	var done uploadDetailResp
	require.NoError(t, json.Unmarshal(doneHTTP.Data, &done))
	assert.Equal(t, file.FileID, done.FileID)
	assert.Equal(t, "completed", done.Status)
	assert.NotEmpty(t, done.CompletedAt)

	// 6) 文件详情与 serve 内容对账。
	detailHTTP := doJSON(t, baseURL, http.MethodGet, "/v1/demo/files/"+file.FileID, nil, nil)
	require.Equal(t, 0, detailHTTP.Code, detailHTTP.Msg)
	var detail fileDetailResp
	require.NoError(t, json.Unmarshal(detailHTTP.Data, &detail))
	assert.Equal(t, file.FileID, detail.FileID)
	assert.Equal(t, contentHash, detail.ContentHash)
	assert.EqualValues(t, len(content), detail.Size)
	assert.Equal(t, "e2e-task", detail.Scene)
	assert.Equal(t, name, detail.Name)

	serveStatus, _, served := doRaw(t, baseURL, http.MethodGet, "/v1/demo/files/"+file.FileID+"/serve", nil, nil)
	require.Equal(t, http.StatusOK, serveStatus)
	assert.Equal(t, content, served, "合并后的对象字节必须与上传内容逐字节一致")
	assert.Equal(t, contentHash, sha256Hex(served))

	// 7) complete 成功后本地分片会话已清理，再列举分片应报错。
	afterList := doError(t, baseURL, http.MethodGet, "/v1/demo/uploads/"+task.UploadID+"/parts", nil, nil)
	assert.NotEqual(t, 0, afterList.Code, "complete 后分片会话已清理，再列举应报业务错误")
}

// TestFileUploadTaskPresigned 覆盖 presigned 上传任务全链路：
// POST /uploads(mode=presigned) → POST /uploads/{id}/presign-url → PUT 整对象 → complete（无需 parts）→ 读回对账。
func TestFileUploadTaskPresigned(t *testing.T) {
	baseURL, shutdown := startServer(t)
	defer shutdown()

	tag := uniqueTag()
	name := tag + "-presigned.txt"
	content := []byte("e2e-presigned-task-" + tag)
	contentHash := sha256Hex(content)

	task := createUploadTask(t, baseURL, name, "e2e-presigned", "presigned", content)
	assert.Equal(t, "presigned", task.Mode)
	assert.Equal(t, "uploading", task.Status)
	assert.Empty(t, task.FileID)

	// 预签名直传地址：POST /uploads/{uploadID}/presign-url
	presignHTTP := doJSON(t, baseURL, http.MethodPost, "/v1/demo/uploads/"+task.UploadID+"/presign-url", nil, nil)
	require.Equal(t, 0, presignHTTP.Code, presignHTTP.Msg)
	var presigned presignResp
	require.NoError(t, json.Unmarshal(presignHTTP.Data, &presigned))
	require.NotEmpty(t, presigned.URL)
	assert.Equal(t, http.MethodPut, presigned.Method)

	putStatus, putResp, _ := doPresignedPut(t, baseURL, presigned, content)
	require.Equal(t, http.StatusOK, putStatus, "预签名直传 PUT 应成功: code=%d msg=%s", putResp.Code, putResp.Msg)
	require.Equal(t, 0, putResp.Code, putResp.Msg)

	// 完成上传任务：presigned 模式无需回传 parts（发送空对象）。
	completeHTTP := doJSON(t, baseURL, http.MethodPost, "/v1/demo/uploads/"+task.UploadID+"/complete", nil,
		map[string]any{})
	require.Equal(t, 0, completeHTTP.Code, completeHTTP.Msg)
	var file fileDetailResp
	require.NoError(t, json.Unmarshal(completeHTTP.Data, &file))
	require.NotEmpty(t, file.FileID)
	assert.Equal(t, contentHash, file.ContentHash)
	assert.EqualValues(t, len(content), file.Size)
	assert.Equal(t, name, file.Name)
	assert.Equal(t, "e2e-presigned", file.Scene)

	// 上传任务完成态
	doneHTTP := doJSON(t, baseURL, http.MethodGet, "/v1/demo/uploads/"+task.UploadID, nil, nil)
	var done uploadDetailResp
	require.NoError(t, json.Unmarshal(doneHTTP.Data, &done))
	assert.Equal(t, "completed", done.Status)
	assert.Equal(t, file.FileID, done.FileID)
	assert.NotEmpty(t, done.CompletedAt)

	// serve 读回内容一致
	serveStatus, _, served := doRaw(t, baseURL, http.MethodGet, "/v1/demo/files/"+file.FileID+"/serve", nil, nil)
	require.Equal(t, http.StatusOK, serveStatus)
	assert.Equal(t, content, served)

	// 用例体内显式删除文件（软删），cleanup 兜底清库。
	require.Equal(t, 0, doJSON(t, baseURL, http.MethodDelete, "/v1/demo/files/"+file.FileID, nil, nil).Code)
}

// TestFileUploadTaskAbort 覆盖取消上传任务（DELETE /uploads/{uploadID}）：
// 任务置为 aborted、重复取消幂等、aborted 后不能再 complete、也不会产生逻辑文件。
func TestFileUploadTaskAbort(t *testing.T) {
	baseURL, shutdown := startServer(t)
	defer shutdown()

	tag := uniqueTag()
	content := []byte("e2e-abort-task-" + tag)
	contentHash := sha256Hex(content)
	task := createUploadTask(t, baseURL, tag+".bin", "e2e-abort", "multipart", content)

	// 取消（首次）
	abortHTTP := doJSON(t, baseURL, http.MethodDelete, "/v1/demo/uploads/"+task.UploadID, nil, nil)
	require.Equal(t, 0, abortHTTP.Code, abortHTTP.Msg)
	gotHTTP := doJSON(t, baseURL, http.MethodGet, "/v1/demo/uploads/"+task.UploadID, nil, nil)
	var got uploadDetailResp
	require.NoError(t, json.Unmarshal(gotHTTP.Data, &got))
	assert.Equal(t, "aborted", got.Status)
	assert.Empty(t, got.FileID)

	// 重复取消：幂等成功
	repeatHTTP := doJSON(t, baseURL, http.MethodDelete, "/v1/demo/uploads/"+task.UploadID, nil, nil)
	require.Equal(t, 0, repeatHTTP.Code, "重复取消应幂等成功: %s", repeatHTTP.Msg)

	// aborted 后 complete：任务非 uploading → 409 + 业务错误
	status, completeResp, rawBody := doJSONStatus(t, baseURL, http.MethodPost, "/v1/demo/uploads/"+task.UploadID+"/complete", nil,
		map[string]any{"parts": []fileUploadTaskPart{}})
	assert.Equal(t, http.StatusConflict, status, "body: %s", string(rawBody))
	assert.NotEqual(t, 0, completeResp.Code)

	// 不应产生任何逻辑文件
	assert.EqualValues(t, 0, dbCount(t, `SELECT count(*) FROM core_file_blob WHERE content_hash = ?`, contentHash))
}

// TestFilePresignedGetRoundTrip 覆盖「预签名 URL 真能读回内容」的链路：
// redirect 端点签发带 token 的下载地址 → 换到本次随机端口后 GET → 内容与上传一致；
// 篡改 token 或过期时间则必须被拒（签名校验生效）。
func TestFilePresignedGetRoundTrip(t *testing.T) {
	baseURL, shutdown := startServer(t)
	defer shutdown()

	tag := uniqueTag()
	content := []byte("e2e-presigned-" + tag)
	fileID, _, _ := uploadE2EFile(t, baseURL, tag, content)

	redirectStatus, redirectHeader, _ := doRawNoRedirect(t, baseURL, http.MethodGet,
		"/v1/demo/files/"+fileID+"/redirect", nil, nil)
	require.Equal(t, http.StatusFound, redirectStatus, "redirect 应返回 302")
	location := redirectHeader.Get("Location")
	require.NotEmpty(t, location)

	presigned, err := url.Parse(location)
	require.NoError(t, err, "Location 应是合法 URL: %s", location)
	base, err := url.Parse(baseURL)
	require.NoError(t, err)

	rebuild := func(u *url.URL) string {
		return base.Scheme + "://" + base.Host + u.Path + "?" + u.RawQuery
	}

	// 1) 原样（仅换端口）访问预签名 URL：应能读回内容。
	status, _, body := fetchNoRedirect(t, rebuild(presigned))
	require.Equal(t, http.StatusOK, status, "合法预签名 URL 应可直接读取")
	assert.Equal(t, content, body, "预签名读取的内容应与上传一致")

	// 2) 篡改 token：签名不匹配，必须拒绝。
	tampered := *presigned
	query := tampered.Query()
	query.Set("token", "tampered-signature")
	tampered.RawQuery = query.Encode()
	status, _, _ = fetchNoRedirect(t, rebuild(&tampered))
	assert.Equal(t, http.StatusForbidden, status, "篡改 token 应被拒（403）")

	// 3) 篡改过期时间：同样破坏签名，必须拒绝。
	expired := *presigned
	query = expired.Query()
	query.Set("expires", "1")
	expired.RawQuery = query.Encode()
	status, _, _ = fetchNoRedirect(t, rebuild(&expired))
	assert.Equal(t, http.StatusForbidden, status, "篡改 expires 应被拒（403）")

	// 用例体内显式删除，让存储对象与库记录一起回收（cleanup 只兜底清库，不依赖服务存活）。
	require.Equal(t, 0, doJSON(t, baseURL, http.MethodDelete, "/v1/demo/files/"+fileID, nil, nil).Code)
}

// TestFileNegativeOverHTTP 覆盖文件服务/上传任务的反例：
// 缺文件 part、旧路由已删除、不存在的文件/任务、上传任务参数与模式校验。
func TestFileNegativeOverHTTP(t *testing.T) {
	baseURL, shutdown := startServer(t)
	defer shutdown()

	tag := uniqueTag()

	t.Run("upload_without_file_part_rejected", func(t *testing.T) {
		resp := doMultipartFieldsOnly(t, baseURL, "/v1/demo/files",
			map[string]string{"content_hash": sha256Hex([]byte("no-file-part"))})
		assert.NotEqual(t, 0, resp.Code, "缺 file part 应返回业务错误")
	})

	t.Run("detail_missing_file_rejected", func(t *testing.T) {
		resp := doError(t, baseURL, http.MethodGet,
			"/v1/demo/files/00000000-0000-0000-0000-000000000000", nil, nil)
		assert.NotEqual(t, 0, resp.Code, "不存在的文件应返回业务错误")
	})

	t.Run("removed_exists_by_hash_route", func(t *testing.T) {
		status, resp, rawBody := doJSONStatus(t, baseURL, http.MethodPost,
			"/v1/demo/files/exists-by-hash", nil, map[string]any{"content_hash": sha256Hex([]byte("x"))})
		assert.Contains(t, []int{http.StatusNotFound, http.StatusMethodNotAllowed}, status, "body: %s", string(rawBody))
		assert.NotEqual(t, 0, resp.Code)
	})

	t.Run("removed_parts_route_by_file_id", func(t *testing.T) {
		status, resp, rawBody := doJSONStatus(t, baseURL, http.MethodGet,
			"/v1/demo/files/00000000-0000-0000-0000-000000000000/parts", nil, nil)
		assert.Equal(t, http.StatusNotFound, status, "body: %s", string(rawBody))
		assert.NotEqual(t, 0, resp.Code)
	})

	t.Run("removed_query_serve_and_redirect", func(t *testing.T) {
		serveQuery := doError(t, baseURL, http.MethodGet, "/v1/demo/files/serve?file_id=none", nil, nil)
		assert.NotEqual(t, 0, serveQuery.Code)
		assert.Contains(t, serveQuery.Msg, "file not found")
		redirectQuery := doError(t, baseURL, http.MethodGet, "/v1/demo/files/redirect?file_id=none", nil, nil)
		assert.NotEqual(t, 0, redirectQuery.Code)
	})

	t.Run("create_upload_missing_mode_rejected", func(t *testing.T) {
		resp := doError(t, baseURL, http.MethodPost, "/v1/demo/uploads", nil,
			map[string]any{"name": "no-mode.txt"})
		assert.NotEqual(t, 0, resp.Code, "缺 mode 应在绑定阶段被拒")
	})

	t.Run("create_upload_invalid_mode_rejected", func(t *testing.T) {
		resp := doError(t, baseURL, http.MethodPost, "/v1/demo/uploads", nil,
			map[string]any{"mode": "bogus", "name": "bad-mode.txt"})
		assert.NotEqual(t, 0, resp.Code, "非法 mode 应返回业务错误")
	})

	t.Run("upload_task_missing_rejected", func(t *testing.T) {
		missing := "00000000-0000-0000-0000-000000000000"
		getResp := doError(t, baseURL, http.MethodGet, "/v1/demo/uploads/"+missing, nil, nil)
		assert.NotEqual(t, 0, getResp.Code)
		presignResp := doError(t, baseURL, http.MethodPost, "/v1/demo/uploads/"+missing+"/presign-url", nil, nil)
		assert.NotEqual(t, 0, presignResp.Code)
		completeResp := doError(t, baseURL, http.MethodPost, "/v1/demo/uploads/"+missing+"/complete", nil,
			map[string]any{})
		assert.NotEqual(t, 0, completeResp.Code)
		abortResp := doError(t, baseURL, http.MethodDelete, "/v1/demo/uploads/"+missing, nil, nil)
		assert.NotEqual(t, 0, abortResp.Code)
	})

	t.Run("upload_mode_mismatch_conflict", func(t *testing.T) {
		content := []byte("e2e-mode-mismatch-" + tag)
		task := createUploadTask(t, baseURL, tag+"-presigned-mode.bin", "e2e-mode", "presigned", content)

		// presigned 任务不能调用分片接口 /parts（ErrUploadModeMismatch；
		// 分片 handler 走 gincontext.Fail，HTTP 200 + code!=0）
		resp := doError(t, baseURL, http.MethodPost,
			"/v1/demo/uploads/"+task.UploadID+"/parts", nil, map[string]any{"part_number": 1})
		assert.NotEqual(t, 0, resp.Code)
		assert.Contains(t, resp.Msg, "upload mode mismatch")

		// presigned 任务也不能用 GET /parts 列举分片
		listResp := doError(t, baseURL, http.MethodGet,
			"/v1/demo/uploads/"+task.UploadID+"/parts", nil, nil)
		assert.NotEqual(t, 0, listResp.Code)
		assert.Contains(t, listResp.Msg, "upload mode mismatch")
	})
}

// fetchNoRedirect 直接 GET 一个绝对 URL（不跟随重定向），返回状态码与 body。
func fetchNoRedirect(t *testing.T, rawURL string) (int, http.Header, []byte) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, rawURL, nil)
	require.NoError(t, err)
	resp, err := noRedirectClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, resp.Header, body
}
