for (const block of document.querySelectorAll('pre')) {
  const button = document.createElement('button')
  button.type = 'button'
  button.className = 'copy plain'
  button.textContent = 'Copy'
  button.onclick = async () => {
    getSelection().selectAllChildren(block)
    // The clipboard API needs HTTPS or localhost.
    if (navigator.clipboard) await navigator.clipboard.writeText(block.textContent)
    else document.execCommand('copy')
    button.textContent = 'Copied'
    setTimeout(() => { button.textContent = 'Copy' }, 2000)
  }
  block.after(button)
}

const waiting = document.querySelector('[data-wait]')
if (waiting) {
  const check = async () => {
    const answer = await fetch(waiting.dataset.wait).then((r) => r.json()).catch(() => ({}))
    if (answer.app) waiting.textContent = answer.app + ' is connected.'
    else setTimeout(check, 3000)
  }
  check()
}
