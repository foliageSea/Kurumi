# Kurumi 官网

这是独立的静态站点。直接打开 [index.html](index.html) 即可预览；无需构建或安装依赖。

[线上官网](https://foliagesea.github.io/Kurumi/)由 GitHub Pages 托管。向 `main` 分支推送本站文件后，[部署工作流](../.github/workflows/pages.yml)会自动发布 `website/`。

- `site.css` 与 `site.js`：样式与交互。
- `assets/`：KU 标志、立体插画图层、本地字体及许可证。
- `ui.png`、`ui-dark.png`：浅色与深色控制台截图，由 Windows 应用视图渲染。

## 更新软件截图

在 Windows 上从仓库根目录运行：

```powershell
go test -tags=mygo_nowebview ./internal/app -run "^TestBrandDashboard$" -count=1 -args -update-screenshots
```
