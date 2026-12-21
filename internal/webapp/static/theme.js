// Apply the saved palette before the stylesheet paints the page.
;(() => {
  const key = 'verstak.web.theme'
  const root = document.documentElement
  const color = document.querySelector('meta[name="theme-color"]')
  function apply(theme) {
    const light = theme === 'light'
    root.dataset.theme = light ? 'light' : 'dark'
    if (color) color.content = light ? '#f5f5f8' : '#18191f'
    for (const button of document.querySelectorAll('[data-theme-toggle]')) {
      button.title = light ? 'Тёмная тема' : 'Светлая тема'
      button.setAttribute('aria-label', button.title)
    }
  }

  let saved
  try {
    saved = localStorage.getItem(key)
  } catch {
    // Storage may be disabled on the OAuth consent page.
  }
  apply(saved)
  window.addEventListener('storage', (event) => {
    if (event.key === key) apply(event.newValue)
  })
  document.addEventListener('DOMContentLoaded', () => {
    apply(root.dataset.theme)
    for (const button of document.querySelectorAll('[data-theme-toggle]')) {
      button.onclick = () => {
        apply(root.dataset.theme === 'light' ? 'dark' : 'light')
        try {
          localStorage.setItem(key, root.dataset.theme)
        } catch {
          // Keep the new palette for this page even without storage.
        }
      }
    }
  })
})()
