package clipboard

// 忽略规则命中判断（r139）：类型交集、内容正则、正则编译。纯函数便于单测，供 StartPoller 过滤链与 PopupState 回调共用。

import (
	"regexp"

	"github.com/thking/swallowpaste/internal/history"
)

// TypeIntersects 报告本次剪贴板原始类型名集合是否命中忽略清单（任一交集即整条不入库，提取前短路）。
func TypeIntersects(types, ignored []string) bool {
	for _, t := range types {
		for _, ig := range ignored {
			if t == ig {
				return true
			}
		}
	}
	return false
}

// CompilePatterns 编译正则清单，非法条目跳过（UI 编辑时已校验，此处兜底）。
func CompilePatterns(patterns []string) []*regexp.Regexp {
	res := make([]*regexp.Regexp, 0, len(patterns))
	for _, p := range patterns {
		if re, err := regexp.Compile(p); err == nil {
			res = append(res, re)
		}
	}
	return res
}

// ContentMatches 报告条目是否命中任一已编译正则：文本条目匹配文本内容、文件条目（含混合）匹配全部文件路径、图片不匹配。
func ContentMatches(it history.Item, res []*regexp.Regexp) bool {
	if len(res) == 0 {
		return false
	}
	var targets []string
	switch it.Kind {
	case history.KindText:
		targets = []string{it.Text}
	case history.KindFile:
		targets = it.Paths()
	default:
		return false // 图片不参与正则匹配
	}
	for _, re := range res {
		for _, s := range targets {
			if re.MatchString(s) {
				return true
			}
		}
	}
	return false
}
