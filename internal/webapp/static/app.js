'use strict'
const $ = (id) => document.getElementById(id)
const main = document.querySelector('main'),
  dialog = document.querySelector('dialog')
const icons = {
  sun: 'M12 2v2m0 16v2M2 12h2m16 0h2M5 5l1.5 1.5m11 11L19 19M5 19l1.5-1.5m11-11L19 5M17 12a5 5 0 1 1-10 0 5 5 0 1 1 10 0',
  moon: 'M20.5 14A9 9 0 0 1 10 3.5 9 9 0 1 0 20.5 14Z',
  arrow: 'M9 6l6 6-6 6',
  deal: 'M3 3h7v7H3zM14 3h7v7h-7zM3 14h7v7H3zM14 14h7v7h-7z',
  plus: 'M12 5v14M5 12h14',
  x: 'M6 6l12 12M6 18L18 6',
  back: 'M20 12H4l7-7m-7 7 7 7',
  menu: 'M3 6h18M3 12h18M3 18h18',
  star: 'M12 2l3 6.5 7 1-5 5 1 7-6-3.5-6 3.5 1-7-5-5 7-1z',
  layers: 'M2 7l10-5 10 5-10 5zM2 12l10 5 10-5M2 17l10 5 10-5',
  bin: 'M3 6h18M9 6V3h6v3M5 6l1 15h12l1-15M10 10v7m4-7v7',
  clip: 'M20 11l-9 9a6 6 0 0 1-8-8l9-9a4 4 0 0 1 6 6l-9 9a2 2 0 0 1-3-3l8-8',
  folder: 'M2 5h8l2 3h10v12H2z',
  link: 'M10 13l4-4M9 8l4-4a5 5 0 0 1 7 7l-4 4M15 16l-4 4a5 5 0 0 1-7-7l4-4',
  exit: 'M10 4H4v16h6M9 12h12l-5-5m5 5-5 5',
  refresh: 'M20 10a8 8 0 1 0-1 7M20 4v6h-6',
  eye: 'M2 12Q12 -4 22 12Q12 28 2 12M15 12a3 3 0 1 1-6 0 3 3 0 1 1 6 0',
  down: 'M12 3v12l5-5m-5 5-5-5M4 16v5h16v-5',
  move: 'M4 15L16 3l5 5L9 20l-6 1zM13 6l5 5',
  search: 'M17 10a7 7 0 1 1-14 0 7 7 0 1 1 14 0M15 15l6 6',
}
function icon(el, key) {
  el.insertAdjacentHTML(
    'afterbegin',
    '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="' + icons[key] + '"/></svg>',
  )
}
document.querySelectorAll('[data-icon]').forEach((el) => icon(el, el.dataset.icon))
for (const button of document.querySelectorAll('[data-theme-toggle]')) {
  icon(button, 'moon')
  icon(button, 'sun')
}
const base = (p) => p.split('/').pop(),
  parent = (p) => p.split('/').slice(0, -1).join('/')
const title = (p) => base(p).replace(/\.(md|markdown)$/i, ''),
  join = (a, b) => (a ? a + '/' + b : b)
const pathArg = (p) => '?path=' + encodeURIComponent(p)
let device = '',
  space,
  files = [],
  folders = [],
  stars = [],
  prefix = '',
  mode = 'all',
  current,
  dirty = false,
  saving,
  timer,
  toastTimer,
  request = 0,
  opened = 0,
  action
function toast(message) {
  $('toast').textContent = message
  $('toast').hidden = false
  clearTimeout(toastTimer)
  toastTimer = setTimeout(() => ($('toast').hidden = true), 4200)
}
window.onunhandledrejection = (e) => toast(e.reason.message)
async function api(route, data = {}) {
  const multipart = data instanceof FormData
  const response = await fetch('/api/' + route, {
    method: 'POST',
    headers: {
      'X-Verstak': '1',
      'X-Device': device,
      ...(multipart ? {} : { 'Content-Type': 'application/json' }),
    },
    body: multipart ? data : JSON.stringify(data),
  })
  if (!response.ok) {
    if (response.status === 401 && !main.hidden && !route.startsWith('key') && !dirty) {
      main.hidden = true
      $('gate').hidden = false
      dialog.close()
    }
    throw new Error((await response.text()).trim())
  }
  return response.json()
}
const change = (x) => api('change', x)
const store = (k, value) => localStorage.setItem(space + k, JSON.stringify(value))
const load = (k) => JSON.parse(localStorage.getItem(space + k) || 'null')
function clearDraft() {
  localStorage.removeItem(space + 'draft')
}
$('login').onsubmit = async (e) => {
  e.preventDefault()
  $('warning').textContent = ''
  const credentials = { login: $('account').value.trim(), password: $('password').value }
  const button = e.target.querySelector('button')
  button.disabled = true
  try {
    if ($('choose').hidden) {
      const ids = await api('vaults', credentials)
      $('vault').replaceChildren(...(ids.length ? ids : ['Личное']).map((id) => new Option(id, id)))
      if (ids.length > 1) {
        $('choose').hidden = false
        button.textContent = 'Открыть'
        return
      }
    }
    await api('login', { ...credentials, vault: $('vault').value })
    location.reload()
  } catch (err) {
    $('warning').textContent = err.message
    button.disabled = false
  } finally {
    button.disabled = false
  }
}
$('account').oninput = () => ($('choose').hidden = true)
$('logout').onclick = async () => {
  if (!(await flush())) return
  try {
    await api('logout')
  } finally {
    location.reload()
  }
}
function row(tag, text, cls) {
  const node = document.createElement(tag)
  node.textContent = text
  node.className = cls || ''
  return node
}
const collapsed = new Set()
function renderTree() {
  const groups = new Map(), paths = new Set(folders.map(f => f.path))
  for (const f of folders) {
    const dir = paths.has(parent(f.path)) ? parent(f.path) : ''
    if (!groups.has(dir)) groups.set(dir, [])
    groups.get(dir).push(f)
  }
  function branch(dir, container) {
    for (const f of groups.get(dir) || []) {
      const deal = f.kind === 'workspace'
      const line = row('div', '', 'branch' + (deal ? ' deal' : ''))
      const select = row('button', '', prefix === f.path ? 'active' : '')
      select.title = f.path
      select.setAttribute('aria-current', String(prefix === f.path))
      icon(select, deal ? 'deal' : 'folder')
      select.append(row('span', base(f.path)))
      select.onclick = () => filter('', f.path)
      const toggle = row('button', '', 'toggle')
      icon(toggle, 'arrow')
      line.append(toggle, select)
      container.append(line)
      if (!groups.has(f.path)) {
        toggle.hidden = true
        line.classList.add('leaf')
        continue
      }
      const expanded = !collapsed.has(f.path)
      toggle.setAttribute('aria-expanded', String(expanded))
      toggle.setAttribute('aria-label', (expanded ? 'Свернуть ' : 'Раскрыть ') + base(f.path))
      toggle.onclick = () => {
        if (expanded) collapsed.add(f.path)
        else collapsed.delete(f.path)
        store('collapsed', [...collapsed])
        renderTree()
      }
      if (expanded) {
        const children = row('div', '', 'children')
        container.append(children)
        branch(f.path, children)
      }
    }
  }
  $('tree').replaceChildren()
  branch('', $('tree'))
}

function setupPanels() {
  for (const bar of document.querySelectorAll('.splitter')) {
    const panel = bar.parentElement
    const key = bar.dataset.panel
    const min = key === 'side' ? 200 : 256
    function resize(width, save) {
      const max = Math.floor(innerWidth * (key === 'side' ? 0.29 : 0.34))
      const size = Math.max(min, Math.min(max, width))
      main.style.setProperty('--' + key, size + 'px')
      bar.setAttribute('aria-valuemin', min)
      bar.setAttribute('aria-valuemax', max)
      bar.setAttribute('aria-valuenow', size)
      if (save) store(key, size)
    }
    const restore = () => {
      if (innerWidth > 1000) resize(load(key) || (key === 'side' ? 250 : 330), false)
    }
    restore()
    window.addEventListener('resize', restore)
    bar.onpointerdown = e => {
      if (e.button !== 0) return
      e.preventDefault()
      bar.setPointerCapture(e.pointerId)
      const start = e.clientX, width = panel.offsetWidth
      bar.onpointermove = move => resize(width + move.clientX - start, false)
    }
    bar.onlostpointercapture = () => {
      bar.onpointermove = null
      store(key, panel.offsetWidth)
    }
    bar.onkeydown = e => {
      if (!['ArrowLeft', 'ArrowRight'].includes(e.key)) return
      e.preventDefault()
      resize(panel.offsetWidth + (e.key === 'ArrowLeft' ? -12 : 12), true)
    }
  }
}

function render() {
  const nav = [...document.querySelectorAll('[data-mode]')]
  nav.forEach((el) => el.classList.toggle('active', el.dataset.mode === mode))
  $('heading').textContent = prefix ? base(prefix) : nav.find((el) => el.dataset.mode === mode)?.textContent
  $('heading').title = prefix
  renderTree()
  const deal = folders.some(f => f.path === prefix && f.kind === 'workspace')
  const show = files.filter(
    (f) =>
      f.kind === 'file' &&
      (!prefix || (deal ? f.path.startsWith(prefix + '/') : parent(f.path) === prefix)) &&
      (mode !== 'stars' || stars.includes(f.path)) &&
      (mode !== 'docs' || f.blob),
  )
  if ($('sort').selectedIndex) show.sort((a, b) => base(a.path).localeCompare(base(b.path), 'ru'))
  $('list').replaceChildren()
  if (!show.length)
    $('list').append(row('p', $('search').value ? 'Ничего не найдено' : 'Здесь пока пусто', 'empty'))
  for (const f of show) {
    const item = row('button', '', current?.path === f.path ? 'item active' : 'item')
    item.title = f.path
    const time = new Date(f.date).toLocaleDateString('ru', { day: 'numeric', month: 'short' })
    item.append(
      row('strong', (stars.includes(f.path) ? '★  ' : '') + title(f.path)),
      row('p', f.blob ? size(f.blob) : f.text?.replace(/^#+ |\*\*|^- \[.\] /gm, '') || 'Без текста'),
      row('small', time + '  ·  ' + (parent(f.path) || 'Корень')),
    )
    item.onclick = () => (f.deleted ? restore(f) : openFile(f.path))
    $('list').append(item)
  }
  $('star').classList.toggle('active', stars.includes(current?.path))
}
function size(b) {
  return 'Вложение · ' + (b.size / 1024).toLocaleString('ru', { maximumFractionDigits: 1 }) + ' КБ'
}
async function refresh() {
  const ticket = ++request,
    q = $('search').value
  const data = await api('list?q=' + encodeURIComponent(q) + (mode === 'trash' ? '&trash' : ''))
  if (ticket !== request) return
  if (!space) {
    device = data.device
    space = JSON.stringify([data.uid, data.vault]) + ':'
    stars = load('stars') || []
    for (const path of load('collapsed') || []) collapsed.add(path)
    setupPanels()
    $('who').textContent = data.user + ' · ' + data.vault
    $('who').title = $('who').textContent
  }
  if (space !== JSON.stringify([data.uid, data.vault]) + ':')
    throw Error('Сменился аккаунт. Обновите страницу.')
  files = data.files
  if (!q && mode !== 'trash')
    folders = files.filter((f) => f.kind !== 'file').sort((a, b) => a.path.localeCompare(b.path, 'ru'))
  render()
}
async function filter(next, p = '') {
  if (!(await flush())) return
  mode = next
  prefix = p
  for (let path = p; path; path = parent(path)) collapsed.delete(path)
  store('collapsed', [...collapsed])
  if (current && p && parent(current.path) !== p) empty()
  $('search').value = ''
  main.classList.remove('menu', 'reading')
  await refresh()
}
document.querySelectorAll('[data-mode]').forEach((b) => (b.onclick = () => filter(b.dataset.mode)))
$('menu').onclick = () => main.classList.add('menu')
$('close').onclick = () => main.classList.remove('menu')
$('sort').onchange = render
let debounce
$('search').oninput = () => {
  clearTimeout(debounce)
  debounce = setTimeout(refresh, 220)
}
$('refresh').onclick = async () => {
  await refresh()
  toast('Список обновлён')
}
$('back').onclick = async () => {
  if (await flush()) main.classList.remove('reading')
}
function status(text) {
  $('status').textContent = text
}
function count() {
  $('count').textContent = $('body').value.length.toLocaleString('ru') + ' зн.'
}
function setPreview(show) {
  $('preview').hidden = !show
  $('body').hidden = $('tools').hidden = $('count').hidden = show
  $('view').title = show ? 'Вернуться к тексту' : 'Предпросмотр'
}
async function openFile(p, draft) {
  if (!(await flush())) return
  const ticket = ++opened
  const e = draft || (await api('read' + pathArg(p)))
  if (ticket !== opened || dirty) return
  current = e
  main.classList.add('reading')
  $('blank').hidden = true
  $('editor').hidden = false
  $('title').textContent = title(p)
  $('crumb').textContent = parent(p).replaceAll('/', '  /  ') || 'Корень'
  $('body').value = e.text || ''
  $('download').href = '/api/download' + pathArg(p)
  $('view').hidden = !!e.blob
  setPreview(!!e.blob)
  $('preview').replaceChildren()
  if (e.blob) {
    const a = row('a', 'Скачать · ' + size(e.blob))
    a.href = $('download').href
    $('preview').append(a)
    if (/\.(png|jpe?g|gif|webp)$/i.test(p)) {
      const img = new Image()
      img.src = a.href
      $('preview').prepend(img)
    }
  }
  $('conflict').hidden = true
  status(e.blob ? 'Вложение' : 'Сохранено')
  count()
  render()
  if (draft) {
    dirty = true
    status('Черновик')
    $('conflict').hidden = false
  }
}
$('view').onclick = async () => {
  if (!$('preview').hidden) {
    setPreview(false)
    return
  }
  const file = current
  const { html } = await api('preview', { text: $('body').value })
  if (file !== current) return
  // Goldmark disables raw HTML. Only keep links to web pages or vault files.
  const template = document.createElement('template')
  template.innerHTML = html
  for (const el of template.content.querySelectorAll('img,a')) {
    const ref = el.getAttribute(el.tagName === 'IMG' ? 'src' : 'href') || ''
    if (el.tagName === 'A' && /^https?:\/\//i.test(ref)) {
      el.target = '_blank'
      el.rel = 'noopener noreferrer'
      continue
    }
    const u = new URL(location.origin + '/')
    u.pathname = parent(file.path) + '/'
    let p
    try {
      p = decodeURIComponent(new URL(ref, u).pathname.slice(1))
    } catch {
      el.remove()
      continue
    }
    if (el.tagName === 'IMG') {
      el.src = '/api/download' + pathArg(p)
      continue
    }
    el.href = '#'
    el.onclick = (ev) => {
      ev.preventDefault()
      openFile(p)
    }
  }
  $('preview').replaceChildren(template.content)
  setPreview(true)
}
$('star').onclick = () => {
  const p = current.path
  stars = stars.includes(p) ? stars.filter((s) => s !== p) : [p, ...stars]
  store('stars', stars)
  render()
}
function edited() {
  dirty = true
  count()
  status('Черновик')
  store('draft', { ...current, text: $('body').value })
  clearTimeout(timer)
  timer = setTimeout(flush, 900)
}
$('body').oninput = edited
async function flush() {
  clearTimeout(timer)
  while (saving) {
    if (!(await saving)) return false
  }
  if (!dirty) return true
  const text = $('body').value
  status('Сохранение…')
  saving = (async () => {
    try {
      const e = await change({ action: 'update', path: current.path, version: current.version, text })
      current = e
      dirty = $('body').value !== text
      if (!dirty) {
        clearDraft()
        status('Сохранено')
      } else store('draft', { ...e, text: $('body').value })
      $('conflict').hidden = true
      refresh().catch((err) => toast(err.message))
      return true
    } catch (err) {
      status('Ошибка')
      $('conflict').hidden = false
      toast(err.message)
      return false
    } finally {
      saving = null
    }
  })()
  if (!(await saving)) return false
  return !dirty || flush()
}
$('retry').onclick = flush
$('reload').onclick = async () => {
  if (!confirm('Отбросить локальный черновик?')) return
  const p = current.path
  dirty = false
  clearDraft()
  empty()
  await refresh()
  await openFile(p)
}
function empty() {
  current = null
  opened++
  $('editor').hidden = true
  $('blank').hidden = false
  main.classList.remove('reading')
  render()
}
window.onbeforeunload = (e) => {
  if (dirty) {
    e.preventDefault()
    e.returnValue = true
  }
}
document.querySelectorAll('[data-format]').forEach(
  (b) =>
    (b.onclick = () => {
      const el = $('body'),
        a = el.selectionStart,
        z = el.selectionEnd,
        s = b.dataset.format
      const end = s === '[' ? '](https://)' : s.startsWith('*') ? s : ''
      el.setRangeText(s + el.value.slice(a, z) + end, a, z, 'end')
      el.focus()
      el.setSelectionRange(a + s.length, z + s.length)
      edited()
    }),
)
async function show(kind) {
  if (kind !== 'copy' && !(await flush())) return
  action = kind
  const note = ['new', 'copy'].includes(kind),
    key = kind === 'key'
  main.classList.remove('menu')
  $('form').reset()
  $('error').textContent = ''
  $('token').hidden = true
  $('prompt').textContent = {
    new: 'Новая заметка',
    copy: 'Сохранить копию',
    project: 'Новое Дело',
    folder: 'Новая папка',
    move: 'Имя и расположение',
    key: 'Ключ MCP',
  }[kind]
  $('location').hidden = key || kind === 'project'
  const paths = ['', ...folders.map((f) => f.path)]
  $('directory').replaceChildren(...paths.map((p) => new Option(p || 'Корень', p)))
  const root =
    kind === 'move' || kind === 'copy'
      ? parent(current.path)
      : prefix || (kind === 'new' ? folders.find((f) => f.kind === 'workspace')?.path || '' : '')
  const inDeal = folders.some(f => f.path === root && f.kind === 'workspace')
  const useNotes = inDeal && ['new', 'folder'].includes(kind)
  if (useNotes && !paths.includes(join(root, 'Notes')))
    $('directory').add(new Option(join(root, 'Notes'), join(root, 'Notes')))
  $('directory').value = useNotes ? join(root, 'Notes') : root
  $('name').required = !note
  $('name').placeholder = note ? 'Заголовок из первой строки' : key ? 'Имя агента' : 'Название'
  if (kind === 'move') $('name').value = base(current.path)
  $('thought').hidden = !note
  if (kind === 'copy') {
    $('thought').value = $('body').value
    $('name').value = title(current.path) + ' — копия'
  }
  if (kind === 'new') {
    $('thought').value = load('idea') || ''
    if (!prefix && !folders.some((f) => f.kind === 'workspace') && !paths.includes('Входящие')) {
      $('directory').add(new Option('Входящие / Notes (новое Дело)', 'Входящие/Notes', true, true))
    }
  }
  $('access').hidden = !key
  $('confirm').required = key
  $('scope').value = 'read'
  $('endpoint').textContent = location.origin + '/mcp'
  $('submit').textContent = key ? 'Выпустить ключ' : 'Сохранить'
  dialog.showModal()
  $(note ? 'thought' : 'name').focus()
}
$('thought').oninput = () => {
  if (action === 'new') store('idea', $('thought').value)
}
$('cancel').onclick = () => dialog.close()
dialog.onclose = () => {
  $('token').value = ''
  $('confirm').value = ''
}
for (const id of ['new', 'start', 'quick', 'project', 'folder', 'rename', 'copy', 'keys']) {
  $(id).onclick = () => show({ start: 'new', quick: 'new', rename: 'move', keys: 'key' }[id] || id)
}
$('form').onsubmit = async (ev) => {
  ev.preventDefault()
  const button = $('submit')
  button.disabled = true
  try {
    const name = $('name').value.trim(),
      text = $('thought').value,
      dir = $('directory').value
    if (action === 'key') {
      const { token } = await api('key', { name, password: $('confirm').value, scope: $('scope').value })
      $('confirm').value = ''
      $('access').hidden = $('namebox').hidden = true
      $('name').required = $('confirm').required = false
      $('token').hidden = false
      $('token').value = token
      $('token').select()
      button.textContent = 'Копировать ключ'
      action = 'token'
      return
    }
    if (action === 'token') {
      await navigator.clipboard.writeText($('token').value)
      dialog.close()
      toast('Ключ скопирован')
      return
    }
    if (name.includes('/')) throw Error('Выберите папку в списке')
    if (['new', 'copy'].includes(action) && !name && !text.trim())
      throw Error('Напишите текст или название')
    if (['new', 'folder'].includes(action) && base(dir) === 'Notes' &&
        folders.some(f => f.path === parent(dir) && f.kind === 'workspace') && !folders.some(f => f.path === dir)) {
      await change({action: 'folder', path: dir})
      await refresh()
    }
    let result
    if (['new', 'copy'].includes(action)) {
      const auto = text
        .trim()
        .split('\n')[0]
        .replace(/[\\/:*?"<>|#]/g, ' ')
        .trim()
        .slice(0, 55)
      const file = name || auto || 'Заметка ' + Date.now()
      if (dir === 'Входящие/Notes' && !folders.some((f) => f.path === dir)) {
        await change({ action: 'project', path: 'Входящие' })
        await refresh()
      }
      result = await change({
        action: 'create',
        path: join(dir, /\.(md|markdown)$/i.test(file) ? file : file + '.md'),
        text,
      })
      if (action === 'copy') {
        dirty = false
        clearDraft()
      } else store('idea', '')
    } else if (action === 'move') {
      result = await change({
        action: 'move',
        path: current.path,
        version: current.version,
        to: join(dir, name),
      })
    } else result = await change({ action, path: join(dir, name) })
    dialog.close()
    await filter('', result.kind === 'file' ? parent(result.path) : result.path)
    if (result.kind === 'file') await openFile(result.path)
    else empty()
  } catch (err) {
    $('error').textContent = err.message
    if (!dialog.open) toast(err.message)
  } finally {
    button.disabled = false
  }
}
dialog.addEventListener('close', () => ($('namebox').hidden = false))
$('remove').onclick = async () => {
  if (!(await flush()) || !confirm('Переместить «' + base(current.path) + '» в корзину?')) return
  await change({ action: 'delete', path: current.path, version: current.version })
  empty()
  await refresh()
}
async function restore(f) {
  if (!confirm('Восстановить «' + f.path + '»?')) return
  await change({ action: 'restore', path: f.path, version: f.version })
  await filter('', parent(f.path))
  await openFile(f.path)
}
$('upload').onclick = () => $('file').click()
$('file').onchange = async () => {
  const batch = [...$('file').files]
  $('file').value = ''
  if (!(await flush())) return
  const dir = prefix
  for (const f of batch) {
    const p = join(dir, f.name)
    if (/\.(md|txt)$/i.test(p) && f.size < 250000) {
      const text = new TextDecoder('utf-8', { fatal: true }).decode(await f.arrayBuffer())
      await change({ action: 'create', path: p, text })
    } else {
      const data = new FormData()
      data.append('file', f)
      await api('upload' + pathArg(p), data)
    }
    await filter('', dir)
    await openFile(p)
  }
}
document.onkeydown = (e) => {
  if (main.hidden || dialog.open) return
  if (e.key === 'Escape') main.classList.remove('menu')
  if (!e.ctrlKey && !e.metaKey) return
  if (e.code === 'KeyS') {
    e.preventDefault()
    flush()
  }
  if (e.code === 'KeyK') {
    e.preventDefault()
    main.classList.remove('reading')
    $('search').focus()
  }
  if (e.code === 'KeyEnter') {
    e.preventDefault()
    show('new')
  }
}
async function init() {
  try {
    await refresh()
    main.hidden = false
    const draft = load('draft')
    if (draft) await openFile(draft.path, draft)
    else if (innerWidth > 720 && files.some((f) => f.kind === 'file'))
      await openFile(files.find((f) => f.kind === 'file').path)
    setInterval(async () => {
      if (document.hidden || dirty || dialog.open || main.hidden) return
      await refresh()
      const latest = files.find((f) => f.path === current?.path)
      if (!dirty && latest && latest.version !== current.version && !latest.deleted)
        status('Есть новая версия')
    }, 30000)
  } catch (err) {
    $('gate').hidden = !main.hidden
    if (err.message !== 'Требуется вход') toast(err.message)
  }
}
init()
