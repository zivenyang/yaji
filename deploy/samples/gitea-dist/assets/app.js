const button = document.querySelector('#check');
const status = document.querySelector('#status');
let count = 0;
button.addEventListener('click', () => {
  count += 1;
  status.textContent = `已记录 ${count} 次查看 · 页面脚本在独立预览域中运行。`;
});
