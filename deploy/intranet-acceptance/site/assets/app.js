// 用于证明独立预览域确实执行了包内 JS：加载即写 DOM 标记，不依赖点击。
const status = document.querySelector('#status');
const marker = 'preview-js-ok:' + (20 + 22);
status.textContent = marker;
window.__YAJI_PREVIEW_MARKER__ = marker;
const button = document.querySelector('#check');
let count = 0;
button.addEventListener('click', () => {
  count += 1;
  status.textContent = `已记录 ${count} 次查看 · 页面脚本在独立预览域中运行。`;
});
