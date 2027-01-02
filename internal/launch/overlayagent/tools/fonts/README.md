# 覆盖层字体图集源字体

- 字体：**Noto Sans SC Regular 2.004**（`NotoSansSC-Regular.otf`）
- 来源：[notofonts/noto-cjk](https://github.com/notofonts/noto-cjk)，固定提交 `f8d157532fbfaeda587e826d4cd5b21a49186f7c`
- 路径：`Sans/SubsetOTF/SC/NotoSansSC-Regular.otf`
- SHA-256：`faa6c9df652116dde789d351359f3d7e5d2285a2b2a1f04a2d7244df706d5ea9`
- 许可：**SIL Open Font License 1.1**，版权声明与许可全文见同目录 `NotoSansSC-OFL.txt`（取自 [google/fonts/ofl/notosanssc/OFL.txt](https://github.com/google/fonts/blob/main/ofl/notosanssc/OFL.txt)）

`scripts/build-overlay-agent.sh` 会在生成字体图集时按固定提交下载字体到临时目录并校验 SHA-256；字体本体不提交入库，只有许可原文随仓库保存，并在打包时写入 Agent Jar 的 `META-INF/LICENSE-NotoSansSC.txt`。

更新字体版本时，需要同步修改构建脚本中的提交 SHA、下载地址、SHA-256、`FontAtlasGen` 文档与 `cmd/licensegen/collect_java.go` 中的字体版本号，重新生成 `font.png`、`font.txt` 与 `ninevoxel-overlay-agent.jar`。
