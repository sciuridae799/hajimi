// 只挂载使用的只读路由，不开放通用网址解析和其他服务。
import { serve } from '@hono/node-server'
import { OpenAPIHono } from '@hono/zod-openapi'
import { handleV3Error } from './src/v3/error.ts'

const app = new OpenAPIHono().basePath('/v3')
app.onError(handleV3Error())
for (const name of [
  '60s', 'ai-news', 'baidu', 'bili', 'bing', 'douban', 'douyin', 'epic',
  'hacker-news', 'history', 'it-rank', 'quark', 'tieba', 'toutiao', 'zhihu',
]) {
  const routes = await import('./src/v3/routes/' + name + '.ts')
  const key = name.replace(/(^|-)([a-z])/g, (_, prefix, letter) => letter.toUpperCase())
  routes['register' + key + 'Route'](app)
}
serve({ fetch: app.fetch, port: 4399, hostname: '0.0.0.0' })
