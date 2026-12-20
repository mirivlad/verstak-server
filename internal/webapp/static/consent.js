const form = document.querySelector('form')
const choose = document.querySelector('#choose')
const allow = form.querySelector('[value=allow]')
const warning = document.querySelector('#warning')
const { login, password, vault } = form.elements
function ready(value) {
  choose.hidden = value
  allow.hidden = allow.disabled = !value
  for (const label of form.querySelectorAll('#vault, #write')) label.hidden = !value
}
login.oninput = password.oninput = () => ready(false)
choose.onclick = async () => {
  if (!login.reportValidity() || !password.reportValidity()) return
  warning.textContent = ''
  choose.disabled = true
  const credentials = JSON.stringify({ login: login.value.trim(), password: password.value })
  try {
    const response = await fetch('/api/vaults', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', 'X-Verstak': '1' },
      body: credentials,
    })
    if (!response.ok) throw Error(await response.text())
    const ids = await response.json()
    if (credentials !== JSON.stringify({ login: login.value.trim(), password: password.value })) return
    vault.replaceChildren(...(ids.length ? ids : ['Личное']).map((id) => new Option(id, id)))
    ready(true)
  } catch (error) {
    warning.textContent = error.message
  } finally {
    choose.disabled = false
  }
}
