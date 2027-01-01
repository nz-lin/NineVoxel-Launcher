package loader

import "example.com/ninevoxel/launcher/internal/source"

// testSelector 是 loader 包单测共享的来源选择器（原 source 包级默认选择器已移除）。
var testSelector = source.NewSelector(source.SelectorOptions{
	ModeProvider: func() source.Mode { return source.ModeOfficial },
})
