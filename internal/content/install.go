package content

import (
	"context"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"time"
)

// 本文件实现依赖解析计划、HTTPS 下载校验与带事务日志的内容替换。

const installDownloadTimeout = 15 * time.Minute

// contentWriteHook 是测试用的写盘阶段注入点（生产为 nil）。
var contentWriteHook func(step string)

func callContentWriteHook(step string) {
	if contentWriteHook != nil {
		contentWriteHook(step)
	}
}

// kindTrashName 把内容类别映射为回收站与目录使用的子目录名。
func kindTrashName(kind string) string {
	switch kind {
	case KindMod:
		return "mods"
	case KindShader:
		return "shaderpacks"
	default:
		return "resourcepacks"
	}
}

// plannedInstall 是一次安装中已确定版本、文件名、动作与临时路径的单个文件。
type plannedInstall struct {
	version  modrinthVersion
	file     modrinthFile
	fileName string
	kindDir  string
	target   string
	tempRel  string
	tempAbs  string
	action   string
	required bool
	old      *indexedFile
	sha512   string
	size     int64
}

// validateDownloadURL 校验下载地址：生产只允许 HTTPS；HTTP 仅在测试/开发
// 显式注入或 API 本身为本地回环测试服务时允许。
func (s *Service) validateDownloadURL(raw string) (*url.URL, error) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Host == "" {
		return nil, errors.New("下载地址无效")
	}
	switch strings.ToLower(parsed.Scheme) {
	case "https":
		return parsed, nil
	case "http":
		if !s.httpDownloadAllowed(parsed) {
			return nil, errors.New("下载地址必须使用 HTTPS")
		}
		return parsed, nil
	default:
		return nil, errors.New("下载地址协议不受支持")
	}
}

func (s *Service) httpDownloadAllowed(target *url.URL) bool {
	if s.allowHTTP {
		return true
	}
	base, err := url.Parse(s.apiBaseURL())
	if err != nil || !strings.EqualFold(base.Scheme, "http") {
		return false
	}
	host := strings.ToLower(target.Hostname())
	if host != "127.0.0.1" && host != "localhost" && host != "::1" {
		return false
	}
	return strings.EqualFold(host, strings.ToLower(base.Hostname()))
}

func validatePrimaryFile(file modrinthFile) error {
	hash := strings.ToLower(strings.TrimSpace(file.Hashes["sha512"]))
	if len(hash) != 128 {
		return errors.New("缺少有效的 SHA-512 校验值")
	}
	if _, err := hex.DecodeString(hash); err != nil {
		return errors.New("SHA-512 校验值格式无效")
	}
	if strings.TrimSpace(file.URL) == "" {
		return errors.New("文件缺少下载地址")
	}
	if file.Size < 0 || file.Size > maxContentBytes {
		return errors.New("文件大小元数据无效")
	}
	if file.Size == 0 {
		return errors.New("文件大小元数据为 0，拒绝安装")
	}
	return nil
}

// fetchProjectInfo 重新获取项目详情，校验 project_type 与请求类别一致，
// 并返回项目标题（仅用于界面展示任务名称）。安装接口不能只相信前端传入的 kind。
func (s *Service) fetchProjectInfo(ctx context.Context, kind, projectID string) (string, error) {
	var project struct {
		ID          string `json:"id"`
		ProjectType string `json:"project_type"`
		Title       string `json:"title"`
	}
	if err := s.apiGet(ctx, "/project/"+url.PathEscape(projectID), nil, &project); err != nil {
		return "", err
	}
	if strings.TrimSpace(project.ProjectType) == "" {
		return "", errors.New("项目类型缺失，无法校验安装类别")
	}
	if !strings.EqualFold(project.ProjectType, kind) {
		return "", fmt.Errorf("项目类型为 %s，与请求的内容类别 %s 不一致，已拒绝安装", project.ProjectType, kind)
	}
	return strings.TrimSpace(project.Title), nil
}

// validateVersionForInstall 校验版本是否兼容当前实例、属于指定项目，并有可下载且
// 带有效 SHA-512 / 大小的主文件。
func validateVersionForInstall(kind string, ref InstanceRef, version modrinthVersion) error {
	if version.ID == "" {
		return errors.New("版本标识缺失")
	}
	if len(version.GameVersions) > 0 && !containsString(version.GameVersions, ref.MCVersion) {
		return fmt.Errorf("版本 %s 不支持 Minecraft %s", version.VersionNumber, ref.MCVersion)
	}
	if len(version.GameVersions) == 0 {
		return errors.New("版本缺少 Minecraft 版本兼容信息")
	}
	if kind == KindMod {
		if !isModLoader(ref.Loader) {
			return errors.New("当前实例是原版，无法安装模组；请先安装模组加载器")
		}
		if len(version.Loaders) == 0 || !intersectsStrings(version.Loaders, loaderCandidates(ref.Loader)) {
			return fmt.Errorf("版本 %s 不支持当前加载器 %s", version.VersionNumber, ref.Loader)
		}
	}
	file, ok := primaryFile(version)
	if !ok {
		return errors.New("该版本没有可下载的文件")
	}
	if err := validatePrimaryFile(file); err != nil {
		return err
	}
	return nil
}

// fetchVersion 获取单个版本详情；指定 VersionID 时必须校验 projectID 匹配。
func (s *Service) fetchVersion(ctx context.Context, projectID, versionID string) (modrinthVersion, error) {
	if !validModrinthID(versionID) {
		return modrinthVersion{}, errors.New("Modrinth 版本标识无效")
	}
	var version modrinthVersion
	if err := s.apiGet(ctx, "/version/"+url.PathEscape(versionID), nil, &version); err != nil {
		return modrinthVersion{}, err
	}
	if projectID != "" {
		if version.ProjectID != "" && version.ProjectID != projectID {
			return modrinthVersion{}, errors.New("所选版本不属于目标项目")
		}
		if version.ProjectID == "" {
			version.ProjectID = projectID
		}
	}
	if version.ProjectID == "" {
		return modrinthVersion{}, errors.New("版本缺少项目标识")
	}
	return version, nil
}

// listVersionsFor 获取项目兼容当前实例的版本，最新优先。
func (s *Service) listVersionsFor(ctx context.Context, kind string, ref InstanceRef, projectID string) ([]modrinthVersion, error) {
	if !validModrinthID(projectID) {
		return nil, errors.New("Modrinth 项目标识无效")
	}
	query := url.Values{}
	query.Set("game_versions", encodeJSONParam([]string{ref.MCVersion}))
	if kind == KindMod {
		query.Set("loaders", encodeJSONParam(loaderCandidates(ref.Loader)))
	}
	var versions []modrinthVersion
	endpoint := "/project/" + url.PathEscape(projectID) + "/version"
	if err := s.apiGet(ctx, endpoint, query, &versions); err != nil {
		return nil, err
	}
	compatible := make([]modrinthVersion, 0, len(versions))
	for _, version := range versions {
		if version.ProjectID == "" {
			version.ProjectID = projectID
		}
		if version.ProjectID != projectID {
			continue
		}
		if len(version.GameVersions) > 0 && !containsString(version.GameVersions, ref.MCVersion) {
			continue
		}
		if kind == KindMod && len(version.Loaders) > 0 && !intersectsStrings(version.Loaders, loaderCandidates(ref.Loader)) {
			continue
		}
		if _, ok := primaryFile(version); !ok {
			continue
		}
		compatible = append(compatible, version)
	}
	sort.SliceStable(compatible, func(i, j int) bool {
		return compatible[i].DatePublished.After(compatible[j].DatePublished)
	})
	return compatible, nil
}

// dependencyGraph 是解析过程中的图状态。
type dependencyGraph struct {
	nodes    map[string]*dependencyNode
	order    []string
	visiting map[string]bool
	stack    []string
	optional []DependencyItem
	conflict []DependencyConflict
}

type dependencyNode struct {
	version  modrinthVersion
	required bool
	depType  string
	order    int
	// pinned 表示该节点由依赖显式指定了版本；root 表示安装请求的根项目。
	pinned bool
	root   bool
	// title 是项目的 Modrinth 标题，仅用于界面展示任务名称。
	title string
}

func newDependencyGraph() *dependencyGraph {
	return &dependencyGraph{
		nodes:    map[string]*dependencyNode{},
		visiting: map[string]bool{},
	}
}

// resolveRootDependency 解析一个 required 依赖（或根项目）并递归展开其 required 依赖。
func (s *Service) resolveGraphNode(ctx context.Context, g *dependencyGraph, kind string, ref InstanceRef, projectID, pinnedVersionID string, required bool) (*dependencyNode, error) {
	if projectID == "" && pinnedVersionID == "" {
		return nil, errors.New("必需依赖缺少项目或版本标识")
	}
	if projectID != "" && !validModrinthID(projectID) {
		return nil, errors.New("依赖项目标识无效")
	}
	// 先取版本（用于确定 projectID）。
	var version modrinthVersion
	var err error
	if pinnedVersionID != "" {
		version, err = s.fetchVersion(ctx, projectID, pinnedVersionID)
		if err != nil {
			return nil, err
		}
		if projectID == "" {
			projectID = version.ProjectID
		}
	} else {
		if _, err := s.fetchProjectInfo(ctx, kind, projectID); err != nil {
			return nil, err
		}
		versions, listErr := s.listVersionsFor(ctx, kind, ref, projectID)
		if listErr != nil {
			return nil, listErr
		}
		selected, found := chooseCompatibleVersion(versions)
		if !found {
			return nil, fmt.Errorf("没有找到兼容 Minecraft %s 与当前加载器的版本（%s）", ref.MCVersion, projectID)
		}
		version = selected
		if version.ProjectID == "" {
			version.ProjectID = projectID
		}
	}
	if projectID != "" && version.ProjectID != projectID {
		return nil, errors.New("所选版本不属于目标项目")
	}
	projectID = version.ProjectID
	if err := validateVersionForInstall(kind, ref, version); err != nil {
		return nil, fmt.Errorf("版本校验失败（%s）：%w", projectID, err)
	}
	title, err := s.fetchProjectInfo(ctx, kind, projectID)
	if err != nil {
		return nil, err
	}

	if existing, ok := g.nodes[projectID]; ok {
		if pinnedVersionID != "" && existing.version.ID != pinnedVersionID {
			g.conflict = append(g.conflict, DependencyConflict{
				ProjectID:         projectID,
				ExistingVersionID: existing.version.ID,
				RequiredVersionID: pinnedVersionID,
				Reason:            "同一项目被多个依赖要求为不同版本",
			})
			return nil, fmt.Errorf("依赖版本冲突：项目 %s 同时要求 %s 与 %s", projectID, existing.version.ID, pinnedVersionID)
		}
		return existing, nil
	}
	if g.visiting[projectID] {
		chain := append(append([]string{}, g.stack...), projectID)
		return nil, fmt.Errorf("检测到循环依赖：%s", strings.Join(chain, " → "))
	}
	g.visiting[projectID] = true
	g.stack = append(g.stack, projectID)
	node := &dependencyNode{version: version, required: required, depType: "required", pinned: pinnedVersionID != "", title: title}

	for _, dependency := range version.Dependencies {
		depType := strings.ToLower(strings.TrimSpace(dependency.DependencyType))
		switch depType {
		case "required":
			if _, depErr := s.resolveGraphNode(ctx, g, kind, ref, strings.TrimSpace(dependency.ProjectID), strings.TrimSpace(dependency.VersionID), true); depErr != nil {
				delete(g.visiting, projectID)
				g.stack = g.stack[:len(g.stack)-1]
				return nil, fmt.Errorf("解析必需依赖失败：%w", depErr)
			}
		case "optional", "embedded":
			if len(g.conflict) > 0 {
				break
			}
			g.optional = append(g.optional, DependencyItem{
				ProjectID:      strings.TrimSpace(dependency.ProjectID),
				VersionID:      strings.TrimSpace(dependency.VersionID),
				DependencyType: depType,
				Reason:         map[string]string{"optional": "可选依赖，默认不自动安装", "embedded": "内嵌依赖，由项目自行提供"}[depType],
				Required:       false,
			})
		default:
			// 未知依赖类型不擅自安装，避免把非必需内容带入用户实例。
		}
	}
	delete(g.visiting, projectID)
	g.stack = g.stack[:len(g.stack)-1]
	g.nodes[projectID] = node
	g.order = append(g.order, projectID)
	node.order = len(g.order) - 1
	return node, nil
}

// fileIntegrityOK 校验磁盘文件与索引记录的大小与 SHA-512 是否一致。
func fileIntegrityOK(gameDir, kind, fileName string, record indexedFile) (string, int64, string) {
	actual, found := actualContentPath(gameDir, kind, fileName)
	if !found {
		return "文件不存在", 0, ""
	}
	info, err := os.Stat(actual)
	if err != nil || !info.Mode().IsRegular() {
		return "文件不存在", 0, ""
	}
	if record.SizeBytes > 0 && info.Size() != record.SizeBytes {
		return "文件大小与索引不一致", info.Size(), ""
	}
	hash, hashErr := hashFileSHA512(actual)
	if hashErr != nil {
		return "无法校验文件哈希", info.Size(), ""
	}
	if record.SHA512 != "" && !strings.EqualFold(hash, record.SHA512) {
		return "文件 SHA-512 与索引不一致", info.Size(), hash
	}
	return "", info.Size(), hash
}

func hashFileSHA512(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hasher := sha512.New()
	if _, err := io.Copy(hasher, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hasher.Sum(nil)), nil
}

// buildDependencyPlan 生成结构化的依赖安装计划与待下载文件列表。
func (s *Service) buildDependencyPlan(ctx context.Context, paths instancePaths, kind string, req InstallRequest) (DependencyPlan, []plannedInstall, contentIndex, error) {
	plan := DependencyPlan{}
	if !validModrinthID(req.ProjectID) {
		return plan, nil, contentIndex{}, errors.New("Modrinth 项目标识无效")
	}
	if kind == KindMod && !isModLoader(paths.Ref.Loader) {
		return plan, nil, contentIndex{}, errors.New("当前实例是原版，无法安装模组；请先安装模组加载器")
	}
	index, err := readContentIndex(paths.IndexFile)
	if err != nil {
		return plan, nil, contentIndex{}, err
	}
	g := newDependencyGraph()
	root, err := s.resolveGraphNode(ctx, g, kind, paths.Ref, req.ProjectID, strings.TrimSpace(req.VersionID), false)
	if err != nil {
		if len(g.conflict) > 0 {
			plan.Conflict = g.conflict
		}
		return plan, nil, index, err
	}
	if node := g.nodes[root.version.ProjectID]; node != nil {
		node.root = true
	}
	if len(g.conflict) > 0 {
		plan.Conflict = g.conflict
		return plan, nil, index, fmt.Errorf("依赖版本冲突：%s", g.conflict[0].Reason)
	}
	plan.RootTitle = root.title

	existingByProject := map[string]indexedFile{}
	for _, record := range index.Files {
		if record.Kind == kind && record.ProjectID != "" {
			existingByProject[record.ProjectID] = record
		}
	}
	nextIndex := index.clone()
	targetDir := kindTargetDir(paths.GameDir, kind)
	if err := ensureContentDirectory(targetDir); err != nil {
		return plan, nil, index, err
	}
	reserved := map[string]bool{}
	planned := make([]plannedInstall, 0, len(g.order))
	nowMS := s.currentTime().UnixMilli()

	// 第一轮：先判定 keep，并占用它们的文件名。
	type pendingNode struct {
		node   *dependencyNode
		item   DependencyItem
		oldRec *indexedFile
		reason string
	}
	pendings := make([]pendingNode, 0, len(g.order))
	for _, projectID := range g.order {
		node := g.nodes[projectID]
		file, ok := primaryFile(node.version)
		if !ok {
			return plan, nil, index, fmt.Errorf("版本 %s 没有可下载文件", node.version.VersionNumber)
		}
		desired := safeFileName(file.Filename)
		if desired == "" {
			if parsed, parseErr := url.Parse(strings.TrimSpace(file.URL)); parseErr == nil {
				desired = safeFileName(filepath.Base(parsed.Path))
			}
		}
		if desired == "" {
			return plan, nil, index, errors.New("下载文件名无效")
		}
		item := DependencyItem{
			ProjectID:      projectID,
			VersionID:      node.version.ID,
			VersionNumber:  node.version.VersionNumber,
			FileName:       desired,
			SizeBytes:      file.Size,
			SHA512:         strings.ToLower(file.Hash("sha512")),
			DependencyType: node.depType,
			Required:       node.required,
		}
		oldRec, hasOld := existingByProject[projectID]
		var oldRecPtr *indexedFile
		if hasOld {
			copyRec := oldRec
			oldRecPtr = &copyRec
		}
		if hasOld {
			reason, _, _ := fileIntegrityOK(paths.GameDir, kind, oldRec.FileName, oldRec)
			if oldRec.VersionID == node.version.ID && reason == "" && oldRec.SHA512 != "" && strings.EqualFold(oldRec.SHA512, item.SHA512) {
				item.Reason = "已安装版本满足要求且文件完整"
				plan.Keep = append(plan.Keep, item)
				reserved[strings.ToLower(oldRec.FileName)] = true
				// keep：确保索引记录保留。
				continue
			}
			// 必需依赖未锁定版本时：若已安装版本自身兼容当前实例且文件完整，
			// 保留已安装版本，不强行升级到最新版本。
			if !node.root && !node.pinned && reason == "" && oldRec.VersionID != "" && existingSatisfiesRequirement(kind, paths.Ref, oldRec) {
				keepItem := item
				keepItem.VersionID = oldRec.VersionID
				keepItem.VersionNumber = oldRec.VersionNumber
				keepItem.FileName = oldRec.FileName
				keepItem.SizeBytes = oldRec.SizeBytes
				keepItem.SHA512 = oldRec.SHA512
				keepItem.Reason = "已安装版本满足依赖要求且文件完整"
				plan.Keep = append(plan.Keep, keepItem)
				reserved[strings.ToLower(oldRec.FileName)] = true
				continue
			}
		}
		pendings = append(pendings, pendingNode{node: node, item: item, oldRec: oldRecPtr, reason: ""})
	}

	// 第二轮：为需要下载的节点分配不冲突的文件名并确定 install / replace。
	for _, pending := range pendings {
		node := pending.node
		file, _ := primaryFile(node.version)
		desired := safeFileName(file.Filename)
		if desired == "" {
			if parsed, parseErr := url.Parse(strings.TrimSpace(file.URL)); parseErr == nil {
				desired = safeFileName(filepath.Base(parsed.Path))
			}
		}
		action := "install"
		item := pending.item
		oldRec := pending.oldRec
		if oldRec != nil {
			action = "replace"
			item.Reason = "版本或文件完整性不满足要求，将替换为 " + node.version.VersionNumber
		}
		// 文件名选择：替换自己的旧文件可以复用旧文件名；其余冲突追加序号。
		oldFileName := ""
		if oldRec != nil {
			oldFileName = oldRec.FileName
		}
		candidate := desired
		if oldRec != nil && oldRec.FileName != desired {
			// 保留旧文件名也可以，但以新版本主文件名更符合用户预期；若新名空闲则用新名。
			candidate = desired
		}
		for suffix := 2; ; suffix++ {
			lower := strings.ToLower(candidate)
			conflict := reserved[lower]
			if !conflict {
				if candidate == oldFileName {
					// 自己旧版本的文件将被移入回收站，允许复用。
				} else if _, statErr := os.Lstat(filepath.Join(targetDir, candidate)); statErr == nil {
					conflict = true
				}
			}
			if !conflict {
				break
			}
			ext := filepath.Ext(desired)
			stem := strings.TrimSuffix(desired, ext)
			candidate = fmt.Sprintf("%s-%d%s", stem, suffix, ext)
		}
		reserved[strings.ToLower(candidate)] = true
		item.FileName = candidate
		if action == "replace" {
			plan.Replace = append(plan.Replace, item)
		} else {
			plan.Install = append(plan.Install, item)
		}
		planned = append(planned, plannedInstall{
			version:  node.version,
			file:     file,
			fileName: candidate,
			kindDir:  kindTrashName(kind),
			target:   filepath.Join(targetDir, candidate),
			action:   action,
			required: node.required,
			old:      oldRec,
			sha512:   item.SHA512,
			size:     file.Size,
		})
		// 在 IndexAfter 中登记新记录。
		if oldRec != nil {
			delete(nextIndex.Files, indexKey(kind, oldRec.FileName))
		}
		nextIndex.Files[indexKey(kind, candidate)] = indexedFile{
			Kind:          kind,
			FileName:      candidate,
			ProjectID:     node.version.ProjectID,
			VersionID:     node.version.ID,
			Name:          node.version.Name,
			VersionNumber: node.version.VersionNumber,
			SHA512:        item.SHA512,
			SizeBytes:     file.Size,
			InstalledAtMS: nowMS,
			Origin:        OriginLauncher,
			Loaders:       append([]string{}, node.version.Loaders...),
			GameVersions:  append([]string{}, node.version.GameVersions...),
		}
	}
	plan.Optional = g.optional
	if plan.Optional == nil {
		plan.Optional = []DependencyItem{}
	}
	if plan.Install == nil {
		plan.Install = []DependencyItem{}
	}
	if plan.Keep == nil {
		plan.Keep = []DependencyItem{}
	}
	if plan.Replace == nil {
		plan.Replace = []DependencyItem{}
	}
	return plan, planned, nextIndex, nil
}

// existingSatisfiesRequirement 判断索引中的已安装版本是否满足未锁定版本的
// 必需依赖要求（Minecraft 版本、加载器均兼容，且元数据存在）。
func existingSatisfiesRequirement(kind string, ref InstanceRef, record indexedFile) bool {
	if record.ProjectID == "" || record.VersionID == "" {
		return false
	}
	if len(record.GameVersions) == 0 || !containsString(record.GameVersions, ref.MCVersion) {
		return false
	}
	if kind == KindMod {
		if len(record.Loaders) == 0 || !intersectsStrings(record.Loaders, loaderCandidates(ref.Loader)) {
			return false
		}
	}
	return true
}

// PlanInstall 只解析并返回依赖计划，不下载、不写盘。
func (s *Service) PlanInstall(req InstallRequest) (DependencyPlan, error) {
	paths, err := s.resolveInstance(req.InstanceID)
	if err != nil {
		return DependencyPlan{}, err
	}
	kind, ok := normalizeKind(req.Kind)
	if !ok {
		return DependencyPlan{}, errors.New("不支持的内容类别")
	}
	ctx := context.Background()
	plan, _, _, err := s.buildDependencyPlan(ctx, paths, kind, req)
	return plan, err
}

// prepareDownload 下载单个文件到确定性临时路径并校验大小与 SHA-512。
func (s *Service) downloadToVerified(ctx context.Context, file modrinthFile, targetAbs string) (string, int64, string, error) {
	downloadURL, err := s.validateDownloadURL(file.URL)
	if err != nil {
		return "", 0, "", err
	}
	if err := validatePrimaryFile(file); err != nil {
		return "", 0, "", err
	}
	expectedHash := strings.ToLower(strings.TrimSpace(file.Hashes["sha512"]))
	requestCtx, cancel := context.WithTimeout(ctx, installDownloadTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(requestCtx, http.MethodGet, downloadURL.String(), nil)
	if err != nil {
		return "", 0, "", errors.New("无法构造下载请求")
	}
	request.Header.Set("User-Agent", s.requestUserAgent())
	request.Header.Set("Accept", "*/*")
	response, err := s.httpClient().Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return "", 0, "", errors.New("下载已取消")
		}
		return "", 0, "", errors.New("网络请求失败，请检查网络或代理设置")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return "", 0, "", fmt.Errorf("下载服务器返回 HTTP %d", response.StatusCode)
	}
	if response.ContentLength >= 0 && file.Size > 0 && response.ContentLength != file.Size {
		return "", 0, "", errors.New("下载文件大小与元数据不一致")
	}
	if err := os.MkdirAll(filepath.Dir(targetAbs), 0o755); err != nil {
		return "", 0, "", errors.New("无法创建下载目录")
	}
	_ = os.Remove(targetAbs)
	temp, err := os.OpenFile(targetAbs, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return "", 0, "", errors.New("无法创建下载临时文件，请检查目录权限")
	}
	cleanup := func() {
		_ = temp.Close()
		_ = os.Remove(targetAbs)
	}
	hasher := sha512.New()
	limit := maxContentBytes + 1
	if file.Size > 0 {
		limit = file.Size + 1
	}
	written, copyErr := io.Copy(io.MultiWriter(temp, hasher), io.LimitReader(response.Body, limit))
	if copyErr != nil {
		cleanup()
		if ctx.Err() != nil {
			return "", 0, "", errors.New("下载已取消")
		}
		return "", 0, "", errors.New("下载中断，请检查网络后重试")
	}
	if written > maxContentBytes {
		cleanup()
		return "", 0, "", errors.New("下载文件超过大小上限")
	}
	if file.Size > 0 && written != file.Size {
		cleanup()
		return "", 0, "", errors.New("下载文件大小与元数据不一致")
	}
	if err := temp.Sync(); err != nil {
		cleanup()
		return "", 0, "", errors.New("写入下载临时文件失败")
	}
	if err := temp.Close(); err != nil {
		_ = os.Remove(targetAbs)
		return "", 0, "", errors.New("写入下载临时文件失败")
	}
	actualHash := hex.EncodeToString(hasher.Sum(nil))
	if !strings.EqualFold(actualHash, expectedHash) {
		_ = os.Remove(targetAbs)
		return "", 0, "", errors.New("SHA-512 校验失败，文件可能损坏")
	}
	return targetAbs, written, actualHash, nil
}

// transactionID 生成内容事务标识（时间戳前缀便于回收站按时间排序）。
func (s *Service) transactionID() string {
	return fmt.Sprintf("%d", s.currentTime().UnixNano())
}

// cleanupPlannedTemps 删除尚未提交的临时下载文件。
func cleanupPlannedTemps(plans []plannedInstall) {
	for _, plan := range plans {
		if plan.tempAbs != "" {
			_ = os.Remove(plan.tempAbs)
		}
	}
}

// installFiles 在已有下载完成的临时文件基础上，事务化替换并提交索引。
//
// 调用方必须已持有实例写锁并确认实例可写；本函数在写索引前再次核对索引快照。
func (s *Service) installFiles(ctx context.Context, paths instancePaths, kind string, plans []plannedInstall, indexBefore, indexAfter contentIndex, onCommit func(current, total int)) ([]InstalledFile, error) {
	if len(plans) == 0 {
		return []InstalledFile{}, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// 写锁内再次读取索引，避免下载期间被其他写操作改掉。
	currentIndex, err := readContentIndex(paths.IndexFile)
	if err != nil {
		return nil, err
	}
	if !reflect.DeepEqual(currentIndex.Files, indexBefore.Files) {
		return nil, errors.New("内容索引在安装期间发生变化，请重试")
	}
	txnID := s.transactionID()
	txn := &contentTransaction{
		ID:          txnID,
		Operation:   txnOperationInstall,
		InstanceID:  paths.Meta.ID,
		Phase:       "prepared",
		IndexBefore: indexBefore,
		IndexAfter:  indexAfter,
		CreatedAtMs: s.currentTime().UnixMilli(),
	}
	for position := range plans {
		plan := &plans[position]
		relTarget, relErr := relativeToGame(paths.GameDir, plan.target)
		if relErr != nil {
			return nil, relErr
		}
		relTemp, tempErr := relativeToGame(paths.GameDir, plan.tempAbs)
		if tempErr != nil {
			return nil, tempErr
		}
		txn.NewFiles = append(txn.NewFiles, txnFile{
			Path: relTarget, TempPath: relTemp, SHA512: plan.sha512, SizeBytes: plan.size,
		})
		if plan.old != nil {
			oldPath, found := actualContentPath(paths.GameDir, kind, plan.old.FileName)
			if found {
				oldRel, oldRelErr := relativeToGame(paths.GameDir, oldPath)
				if oldRelErr != nil {
					return nil, oldRelErr
				}
				trashRel := filepath.ToSlash(filepath.Join(contentTrashDirName, kindTrashName(kind), txnID+"-"+plan.old.FileName))
				txn.OldFiles = append(txn.OldFiles, txnFile{Path: oldRel, TrashPath: trashRel})
			}
		}
	}
	if err := writeContentTransaction(paths.GameDir, txn); err != nil {
		return nil, err
	}
	rollback := func(cause error) ([]InstalledFile, error) {
		if _, recoverErr := rollbackContentTransaction(paths.GameDir, paths.Meta.ID); recoverErr != nil {
			return nil, fmt.Errorf("%v；回滚事务失败：%w", cause, recoverErr)
		}
		return nil, cause
	}
	checkCanceled := func() ([]InstalledFile, error, bool) {
		if err := ctx.Err(); err != nil {
			files, rollbackErr := rollback(context.Canceled)
			if rollbackErr != nil {
				return files, rollbackErr, true
			}
			return nil, context.Canceled, true
		}
		return nil, nil, false
	}
	// 1) 旧文件移入回收站。
	callContentWriteHook("before-old")
	if files, err, canceled := checkCanceled(); canceled {
		return files, err
	}
	for _, old := range txn.OldFiles {
		if files, err, canceled := checkCanceled(); canceled {
			return files, err
		}
		oldAbs, _ := transactionFileAbs(paths.GameDir, old.Path)
		trashAbs, _ := transactionFileAbs(paths.GameDir, old.TrashPath)
		if trashAbs == "" {
			return rollback(errors.New("回收站路径无效"))
		}
		if err := os.MkdirAll(filepath.Dir(trashAbs), 0o755); err != nil {
			return rollback(errors.New("无法创建内容回收目录"))
		}
		if err := os.Rename(oldAbs, trashAbs); err != nil {
			return rollback(errors.New("无法移动旧内容到回收站，文件可能正被占用"))
		}
	}
	txn.Phase = "moved-old"
	if err := writeContentTransaction(paths.GameDir, txn); err != nil {
		return rollback(err)
	}
	callContentWriteHook("after-old")
	if files, err, canceled := checkCanceled(); canceled {
		return files, err
	}
	// 2) 新文件原子改名就位。
	for _, file := range txn.NewFiles {
		callContentWriteHook("before-new")
		if files, err, canceled := checkCanceled(); canceled {
			return files, err
		}
		tempAbs, _ := transactionFileAbs(paths.GameDir, file.TempPath)
		targetAbs, _ := transactionFileAbs(paths.GameDir, file.Path)
		if err := os.Rename(tempAbs, targetAbs); err != nil {
			return rollback(errors.New("无法写入已下载的内容文件，请检查文件占用与目录权限"))
		}
	}
	txn.Phase = "written"
	if err := writeContentTransaction(paths.GameDir, txn); err != nil {
		return rollback(err)
	}
	callContentWriteHook("before-index")
	if files, err, canceled := checkCanceled(); canceled {
		return files, err
	}
	// 3) 原子提交索引。
	if onCommit != nil {
		onCommit(len(plans), len(plans))
	}
	if err := writeContentIndex(paths.IndexFile, indexAfter); err != nil {
		return rollback(err)
	}
	// 4) 清理事务日志（旧文件保留在回收站，供用户恢复）。
	removeContentTransaction(paths.GameDir)
	// 清理多余的临时文件（如果 rename 后还有遗留）。
	cleanupPlannedTemps(plans)

	files := make([]InstalledFile, 0, len(plans))
	for _, plan := range plans {
		files = append(files, InstalledFile{
			ProjectID:     plan.version.ProjectID,
			VersionID:     plan.version.ID,
			Name:          plan.version.Name,
			VersionNumber: plan.version.VersionNumber,
			FileName:      plan.fileName,
			SizeBytes:     plan.size,
			Required:      plan.required,
		})
	}
	return files, nil
}

func relativeToGame(gameDir, abs string) (string, error) {
	rel, err := filepath.Rel(gameDir, abs)
	if err != nil {
		return "", errors.New("内容路径无效")
	}
	slash := filepath.ToSlash(rel)
	if _, ok := safeTxnRelative(slash); !ok {
		return "", errors.New("内容路径越界")
	}
	return slash, nil
}

// note: modrinthFile.Hash 为辅助读取哈希字段。
func (f modrinthFile) Hash(algorithm string) string {
	if f.Hashes == nil {
		return ""
	}
	return f.Hashes[algorithm]
}

// ensureContentDirectory 校验目标目录不是符号链接并确保存在。
func ensureContentDirectory(dir string) error {
	info, err := os.Lstat(dir)
	if err == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return errors.New("内容目录不是普通目录，拒绝写入")
		}
		return nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return errors.New("无法访问内容目录")
	}
	if mkdirErr := os.MkdirAll(dir, 0o755); mkdirErr != nil {
		return errors.New("无法创建内容目录")
	}
	return nil
}
