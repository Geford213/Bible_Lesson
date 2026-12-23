import { createHmac, randomUUID } from 'node:crypto'
import { resolve } from 'node:path'
import { fileURLToPath } from 'node:url'
import { defineConfig, loadEnv, type Plugin } from 'vite'
import react from '@vitejs/plugin-react'

const webRoot = fileURLToPath(new URL('.', import.meta.url))
const localDevStudent = {
  id: 900000001,
  first_name: 'Локальный ученик',
  username: 'local_dev_student',
}

function localMiniAppTelegramPlugin(botToken: string): Plugin {
  return {
    name: 'local-miniapp-telegram-shim',
    apply: 'serve',
    transformIndexHtml(html, context) {
      if (context.path !== '/miniapp.html') return html

      // Do not load the real Telegram SDK in the local browser-only mode.
      return html.replace(
        /<script src="https:\/\/telegram\.org\/js\/telegram-web-app\.js[^"]*"><\/script>/,
        '<script src="/__local/telegram-web-app.js"></script>',
      )
    },
    configureServer(server) {
      server.middlewares.use('/__local/telegram-web-app.js', (request, response) => {
        if (request.method !== 'GET') {
          response.statusCode = 405
          response.end()
          return
        }

        const remoteAddress = request.socket.remoteAddress
        if (remoteAddress && ![
          '127.0.0.1',
          '::1',
          '::ffff:127.0.0.1',
        ].includes(remoteAddress)) {
          response.statusCode = 403
          response.end()
          return
        }

        const authDate = Math.floor(Date.now() / 1000)
        const queryID = `local-${randomUUID()}`
        const values = new URLSearchParams()
        values.set('auth_date', String(authDate))
        values.set('query_id', queryID)
        values.set('user', JSON.stringify(localDevStudent))

        const dataCheckString = Array.from(values.entries())
          .sort(([left], [right]) => left.localeCompare(right))
          .map(([key, value]) => `${key}=${value}`)
          .join('\n')
        const secretKey = createHmac('sha256', 'WebAppData').update(botToken).digest()
        const hash = createHmac('sha256', secretKey).update(dataCheckString).digest('hex')
        values.set('hash', hash)

        const initData = values.toString()
        const payload = `(() => {
          const user = ${JSON.stringify(localDevStudent)}
          const webApp = {
            initData: ${JSON.stringify(initData)},
            initDataUnsafe: { user, auth_date: ${authDate}, query_id: ${JSON.stringify(queryID)} },
            colorScheme: 'light',
            themeParams: {},
            isExpanded: true,
            viewportHeight: window.innerHeight,
            viewportStableHeight: window.innerHeight,
            ready() {},
            expand() {},
            setHeaderColor() {},
            setBackgroundColor() {},
            disableVerticalSwipes() {},
            enableClosingConfirmation() {},
            onEvent() {},
            offEvent() {},
          }
          Object.defineProperty(window, 'Telegram', {
            configurable: true,
            value: { WebApp: webApp },
          })
        })();`

        response.statusCode = 200
        response.setHeader('Content-Type', 'application/javascript; charset=utf-8')
        response.setHeader('Cache-Control', 'no-store')
        response.end(payload)
      })
    },
  }
}

export default defineConfig(({ mode }) => {
  const env = loadEnv(mode, process.cwd(), '')
  const backendTarget = env.VITE_DEV_BACKEND_TARGET || 'http://localhost:8080'
  const localMiniAppEnabled = mode === 'miniapp' && Boolean(env.DEV_TELEGRAM_BOT_TOKEN)

  return {
    resolve: {
      alias: {
        '@': resolve(webRoot, 'src'),
      },
    },
    plugins: [
      react(),
      ...(localMiniAppEnabled
        ? [localMiniAppTelegramPlugin(env.DEV_TELEGRAM_BOT_TOKEN)]
        : []),
    ],
    build: {
      rollupOptions: {
        input: {
          admin: resolve(webRoot, 'index.html'),
          miniapp: resolve(webRoot, 'miniapp.html'),
        },
      },
    },
    server: {
      host: mode === 'miniapp' ? '127.0.0.1' : '0.0.0.0',
      port: 5173,
      strictPort: mode === 'miniapp',
      proxy: {
        '/health': {
          target: backendTarget,
          changeOrigin: true,
        },
        '/api': {
          target: backendTarget,
          // Preserve the browser Origin/Host relationship for Mini App same-origin
          // CSRF validation when Playwright proxies requests through Vite.
          changeOrigin: env.VITE_DEV_PROXY_CHANGE_ORIGIN !== 'false',
        },
      },
    },
  }
})
