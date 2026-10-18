export async function checkHealth(): Promise<void> {
  const response = await fetch('/api/health', { signal: AbortSignal.timeout(5000) })
  if (!response.ok) throw new Error(`HTTP ${response.status}`)
  const result: unknown = await response.json()
  if (typeof result !== 'object' || result === null || !('status' in result) || result.status !== 'ok') {
    throw new Error('Unexpected health response')
  }
}
