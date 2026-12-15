import { readFileSync, statSync } from 'node:fs'
import { homedir } from 'node:os'
import { join } from 'node:path'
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
import {
  OTLPExporterBase,
  getSharedConfigurationDefaults,
} from '@opentelemetry/otlp-exporter-base'
import {
  createOtlpHttpExportDelegate,
  httpAgentFactoryFromOptions,
} from '@opentelemetry/otlp-exporter-base/node-http'
import { ProtobufTraceSerializer } from '@opentelemetry/otlp-transformer'

// Keep the harness's global provider and exporter untouched.
export function setup(harness, env = process.env) {
  let configured = env.BARD_OTLP_PORT
  if (configured === undefined) {
    const socket = env.BARD_SOCKET || join(homedir(), '.bard', 'agent.sock')
    try {
      if (!statSync(socket).isSocket()) return
      configured = readFileSync(socket + '.otlp', 'utf8')
    } catch {
      return
    }
  }
  const port = Number(configured)
  if (!Number.isInteger(port) || port < 1 || port > 65535) return
  // Never forward OTEL_EXPORTER_OTLP_HEADERS from a user's remote collector.
  const exporter = new OTLPExporterBase(
    createOtlpHttpExportDelegate(
      {
        ...getSharedConfigurationDefaults(),
        url: 'http://127.0.0.1:' + port + '/v1/traces',
        headers: async () => ({ 'Content-Type': 'application/x-protobuf' }),
        agentFactory: httpAgentFactoryFromOptions({ keepAlive: true }),
        timeoutMillis: 800,
      },
      ProtobufTraceSerializer,
    ),
  )
  return instrumentation(
    harness,
    exporter,
    env.DSH_BARD_TRACEPARENT || env.BARD_TRACEPARENT,
    journal(port),
    env.DSH_BARD_TRACEPARENT ? [] : (env.BARD_SOURCE_CONTEXTS || '').split(',').filter(Boolean),
  )
}

export function instrumentation(harness, exporter, incoming, local, sources = []) {
  const provider = new BasicTracerProvider({
    sampler: new AlwaysOnSampler(),
    spanProcessors: [new SimpleSpanProcessor(exporter)],
  })
  const tracer = provider.getTracer('bard.discovery')
  const propagator = new W3CTraceContextPropagator()
  const outer = propagator.extract(
    ROOT_CONTEXT,
    { traceparent: incoming },
    defaultTextMapGetter,
  )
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
        },
      },
      parent,
    )
    span.end()
    return trace.setSpan(parent, span)
  }
  // Source carriers belong to a single activation, never to all descendants.
  const links = [...new Set(sources)].map((traceparent) => {
    const ctx = propagator.extract(ROOT_CONTEXT, { traceparent }, defaultTextMapGetter)
    const context = trace.getSpanContext(ctx)
    if (!context) throw new Error('Invalid source traceparent')
    return { context }
  })
  if (links.length > 16) throw new Error('At most 16 source contexts per activation')
  function publish(id) {
    const carrier = {}
    propagator.inject(emit(id, 'publish', open(id).root), carrier, defaultTextMapSetter)
    return carrier.traceparent
  }
  function open(id, parent = outer) {
    if (!sessions.has(id)) {
      if (sessions.size >= 256) sessions.delete(sessions.keys().next().value)
      sessions.set(id, {
        linked: links.length > 0,
        root: emit(id, 'open', parent, 0, links.splice(0)),
        pending: new Map(),
        sequence: 0,
        parent,
      })
    }
    return sessions.get(id)
  }
  function dispatch(id, call, shell = false) {
    const s = open(id)
    if (!s.pending.has(call)) {
      if (s.pending.size >= 256) s.pending.delete(s.pending.keys().next().value)
      const entry = shell
        ? candidate(s.root, ++s.sequence)
        : { context: emit(id, 'dispatch', s.root, ++s.sequence) }
      s.pending.set(call, entry)
      if (entry.spanId) local?.note(entry)
    }
    return s.pending.get(call).context
  }
  function shell(id, call) {
    const carrier = {}
    propagator.inject(dispatch(id, call, true), carrier, defaultTextMapSetter)
    const s = open(id)
    const parent = trace.getSpanContext(s.parent) || (s.linked && trace.getSpanContext(s.root))
    return {
      // A downstream process must receive its own delivery contexts.
      BARD_SOURCE_CONTEXTS: '',
      BARD_SESSION: '',
      DSH_BARD_TRACEPARENT: '',
      DSH_BARD_INVOCATION: '',
      BARD_TRACEPARENT: carrier.traceparent,
      BARD_INVOCATION: parent ? parent.traceId + '/' + parent.spanId : '',
    }
  }
  function child(id, call, childID) {
    if (!id || !call || !childID || childID === id) return
    const parent = dispatch(id, call)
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
    else emit(id, 'receive', parent.context, ++s.sequence)
  }
  return {
    open,
    publish,
    child,
    dispatch,
    shell,
    shellResult,
    receive,
    flush: () => Promise.all([provider.forceFlush().catch(() => {}), local?.flush()]),
  }
}
