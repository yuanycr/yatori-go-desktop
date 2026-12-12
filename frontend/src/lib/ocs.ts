type OCSAnswererConfig = {
  name?: string
  url?: string
  method?: string
  contentType?: string
  data?: Record<string, unknown>
  headers?: Record<string, unknown>
  handler?: string
}

function ocsHandler(value: unknown) {
  if (typeof value === 'string') return value
  if (!value || typeof value !== 'object') return ''
  const handler = (value as Record<string, unknown>).handler
  return typeof handler === 'string' ? handler : ''
}

function findOCSField(data: Record<string, unknown> | undefined, envNames: string[], preferredFields: string[] = []) {
  if (!data) return ''
  for (const key of preferredFields) if (key in data) return key
  for (const [key, value] of Object.entries(data)) {
    const source = `${String(value)} ${ocsHandler(value)}`
    if (envNames.some(name => source.includes('${' + name + '}') || new RegExp(`\\benv\\.${name}\\b`).test(source))) return key
  }
  return ''
}

function inferOCSTypeMap(data: Record<string, unknown> | undefined) {
  const handler = ocsHandler(data?.type)
  const aliases: Record<string, string> = {
    single: 'single', multiple: 'multiple', judgement: 'judge', judgment: 'judge',
    judge: 'judge', completion: 'fill', fill: 'fill', short: 'short', shortanswer: 'short',
  }
  const mappings = new Map<string, string>()
  const branch = /env\.type\s*={2,3}\s*(['"])(single|multiple|judgement|judgment|judge|completion|fill|short|shortanswer)\1\s*\?\s*(['"]?)(-?\d+|[A-Za-z_]+)\3/g
  for (const match of handler.matchAll(branch)) {
    const key = aliases[match[2]]
    if (key) mappings.set(key, match[4])
  }
  return [...mappings].map(([key, value]) => `${key}=${value}`).join(',')
}

function inferAnswerPathFromHandler(handler?: string) {
  if (!handler) return 'data'
  const source = handler.replace(/\s+/g, '')
  if (/res\.data(?:\?\.)?\.?(?:questions\[0\]|questions\.0).*?\.answer/.test(source) || source.includes('res.data.questions&&res.data.questions[0]')) return 'data.questions.0.answer'
  if (source.includes('res.data.answers')) return 'data.answers'
  if (source.includes('res.data.answer')) return 'data.answer'
  if (source.includes('res.data.data')) return 'data.data'
  if (source.includes('res.questions[0].answer') || source.includes('res.questions.0.answer')) return 'questions.0.answer'
  if (source.includes('res.answers')) return 'answers'
  if (source.includes('res.answer')) return 'answer'
  return 'data'
}

function inferAnswerSplitFromHandler(handler?: string) {
  if (!handler) return '#'
  // The Go client reads the raw response, before an OCS handler's join().
  return handler.match(/\.split\(\s*(['"])([^'"]+)\1\s*\)/)?.[2] || '#'
}

function collectOCSExtraFields(data: Record<string, unknown> | undefined) {
  const extras: Record<string, unknown> = {}
  if (!data) return extras
  for (const [key, value] of Object.entries(data)) {
    if (key.toLowerCase() === 'token') continue
    if (value && typeof value === 'object' && !Array.isArray(value)) {
      if (typeof (value as Record<string, unknown>).handler === 'string') continue
    }
    if (typeof value === 'string' && (value.includes('${') || value.includes('function(') || value.includes('=>'))) continue
    extras[key] = value
  }
  return extras
}

function inferOCSOptionsFormat(value: unknown) {
  const handler = ocsHandler(value)
  if (/JSON\.stringify\s*\(/i.test(handler)) return 'json'
  if (/\.split\s*\(/i.test(handler)) return 'values'
  if (/Object\.fromEntries|Object\.assign/i.test(handler)) return 'object'
  if (/\benv\./.test(handler)) return 'text'
  if (Array.isArray(value)) return 'array'
  if (value && typeof value === 'object') return 'object'
  if (typeof value === 'string') {
    if (value.includes('${options}')) return 'ocs'
    try {
      const parsed = JSON.parse(value)
      if (Array.isArray(parsed)) return 'array'
      if (parsed && typeof parsed === 'object') return 'object'
    } catch { /* plain text option expression */ }
  }
  return 'text'
}

function isOCSTokenPlaceholder(value: string) {
  const token = value.trim()
  return !token || /^\$\{[^}]+\}$/.test(token) || /^(YOUR_?(TOKEN|KEY|API_KEY)|TOKEN|API_KEY)$/i.test(token)
}

function collectOCSHeaders(headers: Record<string, unknown> | undefined, authHeaderName?: string) {
  const result: Record<string, string> = {}
  for (const [key, value] of Object.entries(headers || {})) {
    const name = key.trim()
    if (!name || name.toLowerCase() === 'content-type' || name.toLowerCase() === authHeaderName?.toLowerCase()) continue
    if (typeof value !== 'string' || !value.trim() || /[\r\n]/.test(name + value) || value.includes('${')) continue
    result[name] = value.trim()
  }
  return result
}

function findOCSHeader(headers: Record<string, unknown> | undefined, name: string) {
  const entry = Object.entries(headers || {}).find(([key]) => key.toLowerCase() === name.toLowerCase())
  return entry ? String(entry[1] ?? '') : ''
}

function parseOCSAnswererConfig(text: string): OCSAnswererConfig {
  const parsed = JSON.parse(text.trim())
  const item = Array.isArray(parsed) ? parsed[0] : parsed
  if (!item || typeof item !== 'object') throw new Error('OCS 配置必须是对象或对象数组')
  return item as OCSAnswererConfig
}

export function importOCS(text: string, current: {url: string; token?: string}) {
  const item = parseOCSAnswererConfig(text)
  const data = item.data || {}
  const authHeader = Object.entries(item.headers || {}).find(([key, value]) =>
    ['authorization', 'x-api-key', 'x-auth-token', 'api-key', 'token'].includes(key.toLowerCase()) &&
    typeof value === 'string' && value.trim() !== '',
  )
  const headerAuth = authHeader ? String(authHeader[1]).trim() : ''
  const dataTokenValue = typeof data.token === 'string' ? data.token.trim() : ''
  const dataToken = isOCSTokenPlaceholder(dataTokenValue) ? '' : dataTokenValue
  const hasDataTokenField = Object.prototype.hasOwnProperty.call(data, 'token')
  if (!item.url || !/^https?:$/.test(new URL(item.url).protocol)) throw new Error('题库配置缺少有效的 HTTP(S) 接口地址')
  const sameEndpoint = current.url === item.url
  const headerToken = headerAuth.replace(/^Bearer\s+/i, '').trim()
  const token = headerToken && !isOCSTokenPlaceholder(headerToken)
    ? headerToken
    : dataToken || (sameEndpoint ? current.token : '') || ''
  let tokenParam = 'token'
  const method = String(item.method || 'POST').toUpperCase()
  const contentTypeHeader = findOCSHeader(item.headers, 'content-type')
  const rawContentType = String(item.contentType || contentTypeHeader || 'application/json').toLowerCase()
  const contentType = rawContentType.includes('form') ? 'form' : 'json'
  let authType = hasDataTokenField || dataToken || token
    ? (method === 'GET' ? 'query' : contentType === 'form' ? 'form' : 'body')
    : 'none'
  if (authHeader) {
    tokenParam = authHeader[0]
    authType = headerAuth.toLowerCase().startsWith('bearer ') ? 'bearer' : 'header'
  }
  const typeMap = inferOCSTypeMap(data) || 'single=single,multiple=multiple,judge=judgement,fill=completion,short=shortanswer'
  const questionField = findOCSField(data, ['title', 'question', 'content'], ['tm', 'title', 'question', 'content']) || 'title'
  const typeField = findOCSField(data, ['type'], ['type']) || 'type'
  const optionsField = findOCSField(data, ['options'], ['options']) || 'options'
  const inferredAnswerPath = inferAnswerPathFromHandler(item.handler)
  const next = {

    protocol: 'ocs',
    extraFields: collectOCSExtraFields(data),
    headers: collectOCSHeaders(item.headers, authHeader?.[0]),
    url: item.url,
    method,
    contentType,
    token,
    tokenParam,
    authType,
    questionField,
    typeField,
    optionsField,
    courseNameField: findOCSField(data, ['courseName', 'coursename', 'course'], ['courseName', 'coursename', 'course']) || '',
    optionsFormat: inferOCSOptionsFormat(data[optionsField]),
    typeMap,
    answerPath: inferredAnswerPath,
    answerSplit: inferAnswerSplitFromHandler(item.handler),
  }
  return { next, name: item.name || item.url }
}
