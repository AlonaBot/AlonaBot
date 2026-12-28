// Package component 提供组件安装、替换、启停和版本切换。
package component

import (
	"cmp"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	"github.com/AlonaBot/AlonaBot/internal/core/packages"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	"github.com/AlonaBot/AlonaBot/internal/core/trust"
	"github.com/AlonaBot/AlonaBot/internal/shared/adminapi"
)

// bundledUpdate 只选择仍绑定官方来源的更高版本，和正式更新共用完整预检。
func (s *Inventory) bundledUpdate(ctx context.Context, id string) (req adminapi.InstallRequest, version string, err error) {
	// 1. 核对组件的官方来源绑定，并确认发行目录中有该组件。
	if s.BundledPackages == "" {
		return req, "", nil
	}
	in, err := s.Catalog.Records.GetInstall(ctx, id)
	if err != nil {
		return req, "", err
	}
	if in.Uninstalled || !trust.MatchesSource(id, in.Source) {
		return req, "", nil
	}
	if _, err := os.Stat(filepath.Join(s.BundledPackages, id)); errors.Is(err, os.ErrNotExist) {
		return req, "", nil
	} else if err != nil {
		return req, "", err
	}

	// 2. 取得随附归档并执行正式安装预检，确保比较的是归档声明中的版本。
	req, err = packages.BundledPackage(s.BundledPackages, id)
	if err != nil {
		return req, "", err
	}
	m, err := s.bundledManifest(ctx, req)
	if err != nil {
		return req, "", err
	}
	if m.ID != id || m.Role != in.Role || m.AdapterID != in.AdapterID || m.Source != in.Source {
		return req, "", problem.Denied("bundled update identity differs from installed binding")
	}

	// 3. 仅将身份一致且高于已安装版本的归档作为更新来源返回。
	if CompareBundledVersions(m.Version, in.Version) <= 0 {
		return req, "", nil
	}
	return req, m.Version, nil
}

type bundledArchive struct {
	path     string
	size     int64
	modified time.Time
}

// bundledManifest 返回通过正式预检的归档清单。预检要解压整个归档，归档未变时沿用上次结果。
func (s *Inventory) bundledManifest(ctx context.Context, req adminapi.InstallRequest) (_ *manifest.Manifest, err error) {
	info, err := os.Stat(req.Archive)
	if err != nil {
		return nil, err
	}
	key := bundledArchive{req.Archive, info.Size(), info.ModTime()}
	if m, ok := s.bundledManifests.Load(key); ok {
		return m.(*manifest.Manifest), nil
	}
	staged, err := s.Archives.prepare(ctx, Installation{InstallRequest: req})
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, staged.Discard()) }()
	s.bundledManifests.Store(key, staged.Manifest)
	return staged.Manifest, nil
}

// CompareBundledVersions 按 SemVer 优先级比较两个已校验的版本，忽略构建元数据。
func CompareBundledVersions(a, b string) int {
	// 1. 比较主、次和补丁版本。数字先比位数，避免转换超长数字时溢出。
	a, _, _ = strings.Cut(a, "+")
	b, _, _ = strings.Cut(b, "+")
	left, leftPre, _ := strings.Cut(a, "-")
	right, rightPre, _ := strings.Cut(b, "-")
	leftParts, rightParts := strings.Split(left, "."), strings.Split(right, ".")
	for i := range leftParts {
		if order := compareBundledNumber(leftParts[i], rightParts[i]); order != 0 {
			return order
		}
	}

	// 2. 主、次和补丁版本相同时，正式版本优先于预发行版本。
	if leftPre == rightPre {
		return 0
	}
	if leftPre == "" {
		return 1
	}
	if rightPre == "" {
		return -1
	}

	// 3. 逐段比较预发行标识；共同前缀相同时，由标识段数决定优先级。
	leftParts, rightParts = strings.Split(leftPre, "."), strings.Split(rightPre, ".")
	for i := range min(len(leftParts), len(rightParts)) {
		l, r := leftParts[i], rightParts[i]
		leftNumeric, rightNumeric := strings.Trim(l, "0123456789") == "", strings.Trim(r, "0123456789") == ""
		order := strings.Compare(l, r)
		switch {
		case leftNumeric && rightNumeric:
			order = compareBundledNumber(l, r)
		case leftNumeric:
			order = -1
		case rightNumeric:
			order = 1
		}
		if order != 0 {
			return order
		}
	}
	return cmp.Compare(len(leftParts), len(rightParts))
}

// compareBundledNumber 按位数和字典序比较已归一的十进制版本段，避免整数溢出。
func compareBundledNumber(a, b string) int {
	if order := cmp.Compare(len(a), len(b)); order != 0 {
		return order
	}
	return strings.Compare(a, b)
}
