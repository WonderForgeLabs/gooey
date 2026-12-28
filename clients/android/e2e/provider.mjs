// An OpenID provider for the sign-in test (sign_in.py): Pomerium sends a
// browser to it, as it would to GitHub or Google. Never use it outside a test:
// it signs anyone in, as one person. Node's own modules only.
import { createPublicKey, generateKeyPairSync, randomUUID, sign } from 'node:crypto'
import { createServer } from 'node:http'

// Pomerium talks to it here; a browser reaches it through Pomerium, over https.
const ISSUER = 'http://127.0.0.1:9000'
const PUBLIC = 'https://provider.sso.test:8443'
const EMAIL = 'maker@example.com'

const { privateKey } = generateKeyPairSync('rsa', { modulusLength: 2048 })
const key = { ...createPublicKey(privateKey).export({ format: 'jwk' }), kid: 'test', alg: 'RS256', use: 'sig' }
const part = (value) => Buffer.from(JSON.stringify(value)).toString('base64url')

function token(claims) {
  const now = Math.floor(Date.now() / 1000)
  const text = `${part({ alg: 'RS256', kid: 'test' })}.${part({ iss: ISSUER, sub: 'maker', iat: now, exp: now + 3600, ...claims })}`
  return `${text}.${sign('RSA-SHA256', Buffer.from(text), privateKey).toString('base64url')}`
}

const codes = new Map()
createServer((request, response) => {
  const url = new URL(request.url, ISSUER)
  const json = (value) => response.writeHead(200, { 'content-type': 'application/json' }).end(JSON.stringify(value))
  // The path alone: a query holds a code.
  console.log(`${request.method} ${url.pathname}`)
  switch (url.pathname) {
    case '/.well-known/openid-configuration':
      return json({
        issuer: ISSUER,
        authorization_endpoint: `${PUBLIC}/authorize`,
        token_endpoint: `${ISSUER}/token`,
        userinfo_endpoint: `${ISSUER}/userinfo`,
        jwks_uri: `${ISSUER}/jwks`,
        id_token_signing_alg_values_supported: ['RS256'],
        response_types_supported: ['code'],
        subject_types_supported: ['public'],
      })
    case '/jwks':
      return json({ keys: [key] })
    case '/userinfo':
      return json({ sub: 'maker', email: EMAIL, email_verified: true, name: 'Maker' })
    case '/authorize': {
      // It asks once, and then it knows this browser.
      if (!/\bknown=1\b/.test(request.headers.cookie ?? '') && !url.searchParams.has('approve')) {
        url.searchParams.set('approve', '1')
        const link = `/authorize?${url.searchParams}`.replaceAll('&', '&amp;')
        return response.writeHead(200, { 'content-type': 'text/html' }).end(
          `<!doctype html><meta name="viewport" content="width=device-width"><title>Provider</title>
           <p style="font:1.5rem system-ui;padding:2rem"><a href="${link}">Approve the test sign-in</a>`)
      }
      const code = randomUUID()
      codes.set(code, { aud: url.searchParams.get('client_id'), nonce: url.searchParams.get('nonce') ?? undefined })
      const back = new URL(url.searchParams.get('redirect_uri'))
      back.searchParams.set('code', code)
      back.searchParams.set('state', url.searchParams.get('state'))
      return response.writeHead(302, { location: back.href, 'set-cookie': 'known=1; Path=/; Secure; HttpOnly' }).end()
    }
    case '/token': {
      let body = ''
      request.on('data', (chunk) => (body += chunk))
      return request.on('end', () => {
        const claims = codes.get(new URLSearchParams(body).get('code'))
        if (!claims) return response.writeHead(400).end()
        json({ access_token: 'test', token_type: 'Bearer', expires_in: 3600, id_token: token({ ...claims, email: EMAIL, email_verified: true, name: 'Maker' }) })
      })
    }
    default:
      return response.writeHead(404).end()
  }
}).listen(9000, '127.0.0.1')
