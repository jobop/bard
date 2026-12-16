import { readFileSync, statSync, lstatSync } from 'node:fs'
import { homedir } from 'node:os'
import { join } from 'node:path'
import * as baggage from './baggage.js'
import { candidate, journal } from './shell.js'
import {
  ROOT_CONTEXT,
  trace,
  defaultTextMapGetter,
  defaultTextMapSetter,
} from '@opentelemetry/api'
import { W3CTraceContextPropagator } from '@opentelemetry/core'
import {
  BasicTracerProvider,
  SimpleSpanProcessor,
  AlwaysOnSampler,
} from '@opentelemetry/sdk-trace-base'
import { isolated, receiver } from './isolation.js'
import { ProtobufTraceSerializer } from '@opentelemetry/otlp-transformer'

// Keep the harness's global provider and exporter untouched.
export const setup = isolated(configure)

function configure(harness, env = process.env, headers) {
  let configured = env.BARD_OTLP_PORT
  if (configured === undefined) {
    const socket = env.BARD_SOCKET || join(homedir(), '.bard', 'agent.sock')
    try {
      if (!statSync(socket).isSocket()) return
      const hint = lstatSync(socket + '.otlp')
      if (!hint.isFile() || hint.size > 16) return
      configured = readFileSync(socket + '.otlp', 'utf8')
    } catch {
      return
    }
  }
  const port = Number(configured)
  if (!Number.isInteger(port) || port < 1 || port > 65535) return
  // Never forward OTEL_EXPORTER_OTLP_HEADERS from a user's remote collector.
  const post = receiver(port)
  const exporter = {
    export(spans, complete) {
      const bytes = ProtobufTraceSerializer.serializeRequest(spans)
      post('/v1/traces', 'application/x-protobuf', bytes)
        .then(ok => complete({ code: ok ? 0 : 1 }))
    },
    shutdown: async () => {},
  }
  // An explicit request carrier replaces inherited context, even when empty.
  const dsh = env.DSH_BARD_TRACEPARENT || env.DSH_BARD_INVOCATION
  const incoming = headers ?? (dsh
    ? { traceparent: env.DSH_BARD_TRACEPARENT, baggage: env.DSH_BARD_BAGGAGE }
    : { traceparent: env.BARD_TRACEPARENT, baggage: env.BARD_BAGGAGE })
  return instrumentation(
    harness,
    exporter,
    incoming,
    journal(post),
    headers || dsh ? [] : (env.BARD_SOURCE_CONTEXTS || '').split(',').filter(Boolean),
  )
}

export function instrumentation(harness, exporter, incoming, local, sources = []) {
  const provider = new BasicTracerProvider({
    sampler: new AlwaysOnSampler(),
    spanProcessors: [new SimpleSpanProcessor(exporter)],
  })
  const tracer = provider.getTracer('bard.discovery')
  const propagator = new W3CTraceContextPropagator()
  const header = (key) => incoming?.get?.(key) ?? incoming?.[key]
  const parentContext = propagator.extract(
    ROOT_CONTEXT,
    { traceparent: typeof incoming === 'string' ? incoming : header('traceparent') },
    defaultTextMapGetter,
  )
  const outer = baggage.extract(parentContext, header('baggage'))
  const sessions = new Map()
  function emit(id, kind, parent, sequence = 0, links = []) {
    const span = tracer.startSpan(
      'bard.' + kind,
      {
        links,
        attributes: {
          'gen_ai.conversation.id': id,
          'bard.harness': harness,
          'bard.sequence': sequence,
          ...(kind === 'open' && baggage.disabled(parent) ? { 'bard.load_upstream': false } : {}),
        },
      },
      parent,
    )
    span.end()
    return trace.setSpan(parent, span)
  }
  // Source carriers belong to a single activation, never to all descendants.
  const incomingSpan = trace.getSpanContext(outer)
  const links = [...new Set(sources)].map((traceparent) => {
    const ctx = propagator.extract(ROOT_CONTEXT, { traceparent }, defaultTextMapGetter)
    const context = trace.getSpanContext(ctx)
    if (!context) throw new Error('Invalid source traceparent')
    return { context }
  }).filter(({ context }) => context.traceId === incomingSpan?.traceId)
  if (links.length > 16) throw new Error('At most 16 source contexts per activation')
  function publish(id) {
    const carrier = {}
    propagator.inject(emit(id, 'publish', open(id).root), carrier, defaultTextMapSetter)
    return carrier.traceparent
  }
  function open(id, parent = outer) {
    if (!sessions.has(id)) {
      if (sessions.size >= 256) sessions.delete(sessions.keys().next().value)
      // A publication can continue a trace without a dispatch. Use this
      // activation's own open span as its key, including for fan-out.
      const linked = links.some(({ context }) => context.spanId === incomingSpan?.spanId)
      sessions.set(id, {
        linked,
        root: emit(id, 'open', parent, 0, links.splice(0)),
        pending: new Map(),
        sequence: 0,
        parent,
      })
    }
    return sessions.get(id)
  }
  // A handoff selects one reply. A resume may also select a later reply.
  // Generic span links, trace IDs and reused session names are not receipts.
  function receiptLinks({resumeFrom, after}) {
    if (resumeFrom == null && after == null) return []
    if (resumeFrom === after) throw Error('Invalid continuation')
    const refs = [['resume', resumeFrom], ['after', after]]
    return refs.filter(([, value]) => value != null).map(([kind, traceparent]) => {
      const ctx = propagator.extract(ROOT_CONTEXT, {traceparent}, defaultTextMapGetter)
      const context = trace.getSpanContext(ctx)
      if (!context) throw Error('Invalid receipt traceparent')
      return {context, attributes: {'bard.link': kind}}
    })
  }
  function dispatch(id, call, shell = false, options = {}) {
    const s = open(id)
    if (!s.pending.has(call)) {
      if (s.pending.size >= 256) s.pending.delete(s.pending.keys().next().value)
      const branch = baggage.restrict(s.root, options.loadUpstream)
      const entry = shell
        ? candidate(branch, ++s.sequence)
        : { context: emit(id, 'dispatch', branch, ++s.sequence, receiptLinks(options)) }
      s.pending.set(call, entry)
      if (entry.spanId) local?.note(entry)
    }
    return s.pending.get(call).context
  }
  function inject(parent) {
    const carrier = {}
    propagator.inject(parent, carrier, defaultTextMapSetter)
    baggage.inject(parent, carrier)
    return carrier
  }
  function headers(id, call, options) {
    return inject(dispatch(id, call, false, options))
  }
  function shell(id, call, options) {
    const carrier = inject(dispatch(id, call, true, options))
    const s = open(id)
    const parent = trace.getSpanContext(s.linked ? s.root : s.parent)
    return {
      // A downstream process must receive its own delivery contexts.
      BARD_SOURCE_CONTEXTS: '',
      BARD_SESSION: '',
      DSH_BARD_TRACEPARENT: '',
      DSH_BARD_INVOCATION: '',
      DSH_BARD_BAGGAGE: '',
      BARD_BAGGAGE: carrier.baggage || '',
      BARD_TRACEPARENT: carrier.traceparent,
      BARD_INVOCATION: parent ? parent.traceId + '/' + parent.spanId : '',
    }
  }
  function child(id, call, childID, options) {
    if (!id || !call || !childID || childID === id) return
    const parent = dispatch(id, call, false, options)
    const old = sessions.get(childID)
    // Reusing a native session in a new round needs a fresh invocation.
    if (old && old.parent !== parent) sessions.delete(childID)
    open(childID, parent)
  }
  // A shell can return before its worker. Only count an explicit, matching
  // delivery marker carried on the actual result channel, never a launch ACK.
  function shellResult(id, call, content, failed = false) {
    const pending = sessions.get(id)?.pending
    const entry = pending?.get(call)
    if (!entry?.spanId) return
    const text = Array.isArray(content)
      ? content.filter(p => p?.type === 'text').map(p => p.text).join('\n')
      : content
    const carrier = {}
    propagator.inject(entry.context, carrier, defaultTextMapSetter)
    const marker = '[bard:delivered:' + carrier.traceparent + ']'
    const end = typeof text === 'string' ? text.trimEnd() : ''
    if (!failed && (end === marker || end.endsWith('\n' + marker))) {
      receive(id, call)
    } else {
      pending.delete(call)
    }
  }
  // Adapters calling receive directly must have observed result delivery.
  function receive(id, call) {
    const s = sessions.get(id)
    const parent = s?.pending.get(call)
    if (!parent) return
    s.pending.delete(call)
    if (parent.spanId) local?.note(parent, ++s.sequence)
    else return inject(emit(id, 'receive', parent.context, ++s.sequence)).traceparent
  }
  return {
    open,
    publish,
    child,
    dispatch,
    headers,
    shell,
    shellResult,
    receive,
    flush: () => Promise.all([provider.forceFlush().catch(() => {}), local?.flush()]),
  }
}
