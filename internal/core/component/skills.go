package component

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"

	"github.com/AlonaBot/AlonaBot/contracts/manifest"
	pb "github.com/AlonaBot/AlonaBot/contracts/pb/alonabotv1"
	"github.com/AlonaBot/AlonaBot/internal/core/problem"
	"github.com/AlonaBot/AlonaBot/internal/core/state/component"
	"github.com/AlonaBot/AlonaBot/internal/shared/componentresources"
)

// Skills 依据安装记录读取当前版本，休眠组件无需启动。目录请求保留已停用项供管理页显示。
func (s *Inventory) Skills(ctx context.Context, query *pb.ComponentSkillsRequest, allowed func(string, string) bool) (*pb.ComponentSkillsResponse, error) {
	installs, err := s.Catalog.Records.Installs(ctx)
	if err != nil {
		return nil, err
	}
	out := &pb.ComponentSkillsResponse{}
	for _, in := range installs {
		if in.Uninstalled || in.Role == component.RoleWebUI || query.Component != "" && query.Component != in.PluginID {
			continue
		}
		entries, err := s.componentSkills(ctx, in, query, allowed)
		if err != nil {
			return nil, fmt.Errorf("component %s skills: %w", in.PluginID, err)
		}
		out.Skills = append(out.Skills, entries...)
	}
	if query.Component != "" && len(out.Skills) == 0 {
		return nil, problem.Precondition("skill unavailable or component revision changed")
	}
	slices.SortStableFunc(out.Skills, func(a, b *pb.ComponentSkill) int { return strings.Compare(a.Component, b.Component) })
	return out, nil
}

// componentSkills 从受信任的清单与目录项构造路径，请求只参与身份匹配。
func (s *Inventory) componentSkills(ctx context.Context, in component.Install, q *pb.ComponentSkillsRequest, allowed func(string, string) bool) (entries []*pb.ComponentSkill, failure error) {
	enabled, err := s.Catalog.Records.Enabled(ctx, in.PluginID)
	if err != nil {
		return nil, err
	}
	enabled = enabled && allowed(q.Profile, in.PluginID)
	if !enabled && (q.Component != "" || q.Profile != "") {
		return nil, nil
	}
	revision := fmt.Sprintf("%s/%x", in.Version, in.BuildDigest)
	var root fs.FS
	var m *manifest.Manifest
	if in.Source == component.DevelopmentSource {
		m, root, _, revision = s.Catalog.DevelopmentPages(in.PluginID)
		if root == nil {
			return nil, nil
		}
	} else {
		dir, err := os.OpenRoot(s.Catalog.Directory(in))
		if err != nil {
			return nil, err
		}
		defer func() { failure = errors.Join(failure, dir.Close()) }()
		root = dir.FS()
		raw, err := fs.ReadFile(root, "plugin.yaml")
		if err != nil {
			return nil, err
		}
		parsed, err := manifest.Parse(raw)
		if err != nil {
			return nil, err
		}
		m = parsed.Manifest
	}
	if q.Component != "" && revision != q.Revision {
		return nil, nil
	}
	base := m.Skills
	if base == "" {
		base = manifest.DefaultSkillsDirectory
	}
	_, err = componentresources.StaticStat(root, base)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	dirs, err := fs.ReadDir(root, base)
	if err != nil {
		return nil, err
	}
	for _, dir := range dirs {
		if !dir.IsDir() || q.Component != "" && q.Directory != dir.Name() {
			continue
		}
		prefix := path.Join(base, dir.Name())
		document := path.Join(prefix, "SKILL.md")
		_, err := componentresources.StaticStat(root, document)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		doc, err := fs.ReadFile(root, document)
		if err != nil {
			return nil, err
		}
		item := &pb.ComponentSkill{Component: in.PluginID, Version: m.Version, Revision: revision, Directory: dir.Name(), Document: doc, Enabled: enabled}
		if q.Component != "" {
			item.Files = map[string][]byte{}
			err = fs.WalkDir(root, prefix, func(name string, d fs.DirEntry, err error) error {
				if err != nil || d.IsDir() {
					return err
				}
				if !d.Type().IsRegular() {
					return fmt.Errorf("invalid skill resource %q", name)
				}
				rel := strings.TrimPrefix(name, prefix+"/")
				if rel == "SKILL.md" {
					return nil
				}
				info, err := d.Info()
				if err != nil {
					return err
				}
				embedded, _ := root.(componentresources.EmbeddedRoot)
				if info.Mode()&0111 != 0 || slices.Contains(embedded.Executable, name) {
					item.ExecutableFiles = append(item.ExecutableFiles, rel)
				}
				item.Files[rel], err = fs.ReadFile(root, name)
				return err
			})
			if err != nil {
				return nil, err
			}
		}
		entries = append(entries, item)
	}
	return entries, nil
}
