// Authored demo assets only. Neither draft input nor imported bytes feed these previews.
export function ridgeMarkup(hasValley: boolean) {
  const ridgeDistance = hasValley ? '6.2' : '5.8'
  return `<!doctype html>
<html lang="zh-CN">
<head>
  <meta charset="UTF-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <meta http-equiv="Content-Security-Policy" content="default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'">
  <title>山行手记示例</title>
  <style>
    body { margin: 0; padding: 16px; color: #202020; background: #fafafa; font: 14px system-ui, sans-serif }
    h2 { margin: 0 0 12px; font-size: 16px }
    button { font: inherit; padding: 6px 11px; margin-right: 8px; border: 1px solid #aaa; border-radius: 5px; background: white; color: #111 }
    svg { width: min(100%, 530px); height: 126px; display: block; margin: 8px 0 }
    button:focus-visible { outline: 2px solid #111; outline-offset: 2px }
  </style>
</head>
<body>
  <h2>山行手记 · 此版本交互示例</h2>
  <button type="button" data-route="ridge" aria-pressed="true">山脊线</button>${hasValley ? '\n  <button type="button" data-route="valley" aria-pressed="false">溪谷线</button>' : ''}
  <svg viewBox="0 0 480 124" role="img" aria-label="徒步路线示意" fill="none">
    <path d="M6 107 108 38l81 33 78-53 92 39 113-34" stroke="#b0b0b0" stroke-width="2"/>
    <path d="M6 117 108 74l81 25 78-50 92 46 113-42" stroke="#ddd" stroke-width="2"/>
    <path id="route" d="M12 107 108 39l81 34 79-54 94 38 102-34" stroke="#2b2b2b" stroke-width="3" stroke-dasharray="6 3"/>
  </svg>
  <p id="result" role="status">山脊线 · ${ridgeDistance} km</p>
  <script>
    const buttons = document.querySelectorAll('button[data-route]');
    for (const button of buttons) {
      button.onclick = () => {
        const valley = button.dataset.route === 'valley';
        for (const entry of buttons) entry.setAttribute('aria-pressed', entry === button);
        document.querySelector('#route').setAttribute('d', valley ? 'M12 117 108 74l81 25 78-50 92 46 105-42' : 'M12 107 108 39l81 34 79-54 94 38 102-34');
        document.querySelector('#result').textContent = valley ? '溪谷线 · 3.8 km' : '山脊线 · ${ridgeDistance} km';
      };
    }
  </script>
</body>
</html>`
}

export const cityReport = `# 城市温度报告

报告按早间、午间、晚间记录读数，体感和测量值分别呈现。

## 观察口径

同一时段分别记录树荫与开阔地的读数，注明天气与记录地点，不用单点读数代表整条街道。

## 示例读数

午间街角的开阔地为 31 °C，树荫下为 28 °C；两处读数仅用于演示报告结构。

以上为内置文本样例，不是实际观测数据。`

export const titlePrompt = '请按「具体」「简短」「适合目录」三种风格改写下列标题：{{标题}}。\n不添加未经确认的数字或结论。'
