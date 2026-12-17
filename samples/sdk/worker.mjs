// A trusted runtime adapter can map host callbacks to the same lifecycle.
export async function install(host, bard) {
  const active = await bard.open(host.alias, host.headers)
  const page = await bard.publishPage(host.source)
  if (page.next !== null || page.publications.length !== 1) throw new Error('unexpected page')
  const unsubscribe = bard.watch(host.source)
  host.source.revision++
  const published = await host.source.changed(host.alias)
  unsubscribe()
  if (host.source.changed) throw new Error('subscription still active')
  await bard.finish(host.alias, active)
  return published
}
