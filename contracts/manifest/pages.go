package manifest

import (
	"errors"
	"fmt"
	"strings"
)

// Pages 声明组件资源根下供管理页面使用的静态目录与展示顺序。
type Pages struct {
	Dir   string `yaml:"dir"`
	Items []Page `yaml:"items"`
}

// Page 的入口和可选图标均相对于 Dir，ID 在组件内唯一。
type Page struct {
	ID    string `yaml:"id"`
	Title string `yaml:"title"`
	Icon  string `yaml:"icon,omitempty"`
	Entry string `yaml:"entry"`
}

// validate 校验作者声明并补齐默认入口。
func (p *Pages) validate() error {
	if p == nil || len(p.Items) == 0 {
		return errors.New("expected a directory and at least one item")
	}
	if err := ValidateRelPath(p.Dir); err != nil {
		return fmt.Errorf("dir: %w", err)
	}
	seen := make(map[string]bool)
	for i := range p.Items {
		item := &p.Items[i]
		if !localIdentifier.MatchString(item.ID) || seen[item.ID] {
			return fmt.Errorf("items[%d]: invalid or duplicate page id %q", i, item.ID)
		}
		seen[item.ID] = true
		if strings.TrimSpace(item.Title) == "" {
			return fmt.Errorf("items[%d]: missing title", i)
		}
		if item.Entry == "" {
			item.Entry = "index.html"
		}
		if err := ValidateRelPath(item.Entry); err != nil {
			return fmt.Errorf("items[%d].entry: %w", i, err)
		}
		if item.Icon != "" {
			if err := ValidateRelPath(item.Icon); err != nil {
				return fmt.Errorf("items[%d].icon: %w", i, err)
			}
		}
	}
	return nil
}

// Files 返回必须随页面目录发布的入口和图标路径，均相对于组件根目录。
func (p *Pages) Files() []string {
	var files []string
	if p != nil {
		for _, item := range p.Items {
			files = append(files, p.Dir+"/"+item.Entry)
			if item.Icon != "" {
				files = append(files, p.Dir+"/"+item.Icon)
			}
		}
	}
	return files
}
