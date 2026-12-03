// 剪贴板工具：navigator.clipboard 仅存在于安全上下文（HTTPS 或 localhost）。
// 面板支持明文内网访问后，非回环明文来源下该 API 为 undefined，
// 必须回退到 document.execCommand('copy')（Chromium/Firefox/Safari 均仍支持）。

export async function copyText(text: string): Promise<boolean> {
  if (navigator.clipboard && window.isSecureContext) {
    try {
      await navigator.clipboard.writeText(text)
      return true
    } catch {
      // 权限被拒/失败时继续走回退
    }
  }
  return copyViaExecCommand(text)
}

// 旧式复制：临时 textarea + execCommand。需同步执行才能在用户手势内生效。
function copyViaExecCommand(text: string): boolean {
  const ta = document.createElement('textarea')
  ta.value = text
  ta.setAttribute('readonly', '')
  ta.style.position = 'fixed'
  ta.style.top = '-9999px'
  document.body.appendChild(ta)
  ta.select()
  ta.setSelectionRange(0, text.length)
  let ok = false
  try {
    ok = document.execCommand('copy')
  } catch {
    ok = false
  }
  ta.remove()
  return ok
}
