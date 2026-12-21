const { chromium } = require('playwright'),
  assert = require('node:assert')
;(async () => {
  const b = await chromium.launch({ executablePath: process.env.CHROMIUM })
  const context = await b.newContext({ viewport: { width: 1280, height: 800 } })
  const p = await context.newPage()
  p.setDefaultTimeout(4000)
  p.on('pageerror', console.error)
  p.on('console', (m) => {
    if (m.type() === 'error') console.log(m.text())
  })
  const click = (id) => p.click('#' + id),
    fill = (id, v) => p.fill('#' + id, v)
  try {
    await p.goto(process.argv[2] + '/')
    const theme = () => p.evaluate(() => getComputedStyle(document.documentElement).colorScheme)
    const toggle = p.locator('[data-theme-toggle]:visible')
    assert.equal(await theme(), 'dark')
    await toggle.click()
    assert.equal(await theme(), 'light')
    await fill('account', 'user')
    await fill('password', 'testpass')
    await p.click('#login button.primary')
    await p.waitForSelector('#library')
    assert.equal(await theme(), 'light')
    assert.equal(await toggle.getAttribute('aria-label'), 'Тёмная тема')
    await click('project')
    await fill('name', 'Мастерская')
    await click('submit')
    await p.waitForSelector('#tree button')
    // Panel widths and branch state must survive reload in this vault.
    for (const id of ['side', 'library']) {
      const bar = p.locator('[data-panel="' + id + '"]')
      const box = await bar.boundingBox()
      await p.mouse.move(box.x + 4, box.y + 120)
      await p.mouse.down()
      await p.mouse.move(box.x + 34, box.y + 120)
      await p.mouse.up()
    }
    await p.click('[aria-label="Свернуть Мастерская"]')
    await p.reload()
    await p.waitForSelector('#new')
    assert.equal(await p.locator('aside').evaluate(el => el.offsetWidth), 280)
    assert.equal(await p.locator('#library').evaluate(el => el.offsetWidth), 360)
    await p.click('[aria-label="Раскрыть Мастерская"]')
    const notes = 'Мастерская/Notes'
    await p.click('#tree button[title="Мастерская"]')
    await p.waitForSelector('#heading:text-is("Мастерская")')
    await click('folder')
    assert.equal(await p.inputValue('#directory'), notes)
    await fill('name', 'Для книг')
    await click('submit')
    await p.waitForSelector('#heading:text-is("Для книг")')
    await click('new')
    assert.equal(await p.inputValue('#directory'), notes + '/Для книг')
    await fill('name', 'Роман')
    await fill('thought', 'Замысел')
    await click('submit')
    await p.waitForSelector('#title:text-is("Роман")')
    await click('folder')
    assert.equal(await p.inputValue('#directory'), notes + '/Для книг')
    await click('cancel')
    await p.click('#tree button[title="Мастерская/Notes"]')
    await p.waitForSelector('#heading:text-is("Notes")')
    assert.equal(await p.locator('.item[title$="Роман.md"]').count(), 0)
    await p.click('#tree button[title="Мастерская/Notes/Для книг"]')
    await p.waitForSelector('#heading:text-is("Для книг")')
    assert.equal(await p.locator('.item').count(), 1)
    await p.click('#tree button[title="Мастерская"]')
    await p.waitForSelector('#heading:text-is("Мастерская")')
    await click('new')
    await fill('name', 'Планы на неделю')
    await fill('thought', '## Понедельник\n\n- [ ] Собрать материалы\n- [ ] Обсудить эскизы с командой')
    await click('submit')
    await fill(
      'body',
      '## Понедельник\n\n- [ ] Собрать материалы\n- [ ] Обсудить эскизы с командой\n\n**Приоритет** — благоустройство сада.',
    )
    await p.waitForTimeout(1400)
    await click('view')
    await p.waitForSelector('#preview strong')
    await click('star')
    const other = await p.context().newPage()
    await other.goto(process.argv[2] + '/')
    await other.fill('#body', 'Правка из другой вкладки')
    await other.waitForSelector('#status:text-is("Сохранено")')
    await click('view')
    await fill('body', 'Локальный черновик')
    await p.waitForSelector('#conflict')
    assert.equal(await p.inputValue('#body'), 'Локальный черновик')
    await click('copy')
    await click('submit')
    await p.waitForSelector('#title:text-is("Планы на неделю — копия")')
    await other.reload()
    await other.click('.item[title$="неделю.md"]')
    await other.waitForSelector('#title:text-is("Планы на неделю")')
    assert.equal(await other.inputValue('#body'), 'Правка из другой вкладки')
    await other.close()
    await p.setViewportSize({ width: 390, height: 844 })
    assert.ok(await p.evaluate(() => document.documentElement.scrollWidth <= innerWidth))
    await click('back')
    await toggle.click()
    assert.equal(await theme(), 'dark')
    await toggle.click()
    assert.equal(await theme(), 'light')
    await click('quick')
    await fill('thought', 'Наброски для проекта')
    await click('submit')
    await p.waitForSelector('#body')
    await click('rename')
    await fill('name', 'Идеи.md')
    await click('submit')
    await p.waitForSelector('#title:text-is("Идеи")')
    p.once('dialog', (d) => d.accept())
    await click('remove')
    await click('menu')
    await p.click('[data-mode=trash]')
    p.once('dialog', (d) => d.accept())
    await p.click('.item[title$="Идеи.md"]')
    await p.waitForSelector('#body')
    await click('back')
    await p.setInputFiles('#file', {
      name: 'doc.pdf',
      mimeType: 'application/pdf',
      buffer: Buffer.from('sample'),
    })
    await p.waitForSelector('#preview a')
    const [dl] = await Promise.all([p.waitForEvent('download'), click('download')])
    assert.equal(
      require('fs')
        .readFileSync(await dl.path())
        .toString(),
      'sample',
    )
    await click('back')
    await fill('search', 'черновик')
    await p.waitForTimeout(500)
    assert.equal(await p.locator('.item').count(), 1)

    await click('menu')
    await click('keys')
    await fill('name', 'Test')
    await fill('confirm', 'testpass')
    await click('submit')
    await p.waitForSelector('#token')
    const token = await p.inputValue('#token')
    for (const [method, params] of [
      [
        'initialize',
        { protocolVersion: '2025-06-18', capabilities: {}, clientInfo: { name: 'smoke', version: '1' } },
      ],
      ['tools/list', {}],
      ['tools/call', { name: 'search', arguments: { query: 'Планы' } }],
    ]) {
      const res = await p.request.post(new URL('/mcp', p.url()).href, {
        headers: { Authorization: 'Bearer ' + token, Accept: 'application/json, text/event-stream' },
        data: { jsonrpc: '2.0', method, id: 1, params },
      })
      assert.equal(res.status(), 200)
      assert.ok((await res.json()).result)
    }
    // Intercept the ChatGPT callback locally. Never send test credentials outside loopback.
    const origin = process.argv[2]
    const redirect = 'https://chatgpt.com/connector_platform_oauth_redirect'
    const registration = await p.request.post(origin + '/oauth/register', {
      data: { redirect_uris: [redirect], token_endpoint_auth_method: 'none' },
    })
    const { client_id } = await registration.json()
    const crypto = require('node:crypto')
    const verifier = crypto.randomBytes(32).toString('base64url')
    const params = new URLSearchParams({
      client_id,
      redirect_uri: redirect,
      response_type: 'code',
      state: 'test',
      resource: origin + '/mcp',
      code_challenge_method: 'S256',
      code_challenge: crypto.createHash('sha256').update(verifier).digest('base64url'),
    })

    await p.goto(origin + '/oauth/authorize?' + params)
    assert.equal(await theme(), 'light')
    await p.fill('[name=login]', 'user')
    await p.fill('[name=password]', 'testpass')
    await click('choose')
    await p.waitForSelector('select[name=vault]')
    assert.equal(await p.inputValue('select[name=vault]'), 'Личное')
    assert.equal(await p.isChecked('[name=write]'), false)
    // Intercept the form submission itself. Routing only the destination
    // would let Chromium follow a redirect outside this test server.
    let callback
    await p.route(origin + '/oauth/authorize?**', async (route) => {
      const response = await route.fetch({ maxRedirects: 0 })
      if (response.status() === 303) callback = new URL(response.headers().location)
      await route.fulfill({ status: 200, contentType: 'text/plain', body: 'callback' })
    })
    await p.click('[value=allow]')
    await p.waitForSelector('body:has-text("callback")')
    assert.ok(callback)
    assert.equal(callback.origin + callback.pathname, redirect)
    assert.equal(callback.searchParams.get('iss'), origin)
    assert.equal(callback.searchParams.get('state'), 'test')
    const code = callback.searchParams.get('code')
    assert.ok(code)
    const result = await p.request.post(origin + '/oauth/token', {
      form: {
        client_id,
        code,
        redirect_uri: redirect,
        code_verifier: verifier,
        grant_type: 'authorization_code',
      },
    })
    assert.equal(result.status(), 200)
    assert.equal((await result.json()).scope, 'mcp:read offline_access')
    console.log('PASS')
  } catch (e) {
    console.error(e)
    process.exitCode = 1
  } finally {
    await b.close()
  }
})()
