'use client'

import { useCallback, useEffect, useMemo, useState } from 'react'
import {
  ReactFlow,
  Background,
  Controls,
  type Node,
  type Edge,
  type NodeMouseHandler,
} from '@xyflow/react'
import '@xyflow/react/dist/style.css'
import { Box, Cpu, HardDrive, Network, Server } from 'lucide-react'
import { fetchTopology, TopologyFetchError, type TopologyResponse } from '@/lib/topology-api'
import { EmptyState } from '@/components/empty-state'
import { Button } from "@enclii/ui-components/button"
import { Badge } from "@enclii/ui-components/badge"
import { TopologyNodeDrawer, TopologyPodDrawer } from './topology-drawers'
import { Spinner } from '@/components/ascii-art/spinner'
import { RefreshIcon } from '@/components/refresh-icon'
import { AsciiBar } from '@/components/ascii-art/ascii-bar'
import { AsciiLamp } from '@/components/ascii-art/ascii-lamp'

const POLL_INTERVAL_MS = 60_000

const phaseColors: Record<string, string> = {
  Running: 'hsl(var(--status-success))',
  Pending: 'hsl(var(--status-warning))',
  Succeeded: 'hsl(var(--status-info))',
  Failed: 'hsl(var(--status-error))',
  Unknown: 'hsl(var(--status-neutral))',
}

const nodeRoleColors: Record<string, string> = {
  'control-plane': 'var(--ascii-violet)',
  worker: 'var(--ascii-blue)',
  builder: 'var(--ascii-cyan)',
  unknown: 'var(--ascii-dim)',
}

function formatRelative(iso: string): string {
  const diff = Date.now() - new Date(iso).getTime()
  const secs = Math.max(0, Math.floor(diff / 1000))
  if (secs < 5) return 'just now'
  if (secs < 60) return `${secs}s ago`
  const mins = Math.floor(secs / 60)
  if (mins < 60) return `${mins}m ago`
  const hrs = Math.floor(mins / 60)
  return `${hrs}h ago`
}

function pct(used: number, capacity: number): number {
  if (!capacity) return 0
  return Math.min(100, Math.round((used / capacity) * 100))
}

interface CanvasGraph {
  nodes: Node[]
  edges: Edge[]
}

function buildGraph(data: TopologyResponse): CanvasGraph {
  const flowNodes: Node[] = []
  const flowEdges: Edge[] = []

  const NODE_WIDTH = 240
  const NODE_GAP_X = 60
  const NODE_Y = 0

  data.nodes.forEach((n, idx) => {
    const cpuPct = pct(n.used.cpu_millicores, n.allocatable.cpu_millicores)
    const memPct = pct(n.used.memory_bytes, n.allocatable.memory_bytes)
    flowNodes.push({
      id: `node:${n.name}`,
      type: 'default',
      position: { x: idx * (NODE_WIDTH + NODE_GAP_X), y: NODE_Y },
      data: {
        label: (
          <div className="text-left text-xs">
            <div className="flex items-center justify-between gap-2 mb-1">
              <span className="font-semibold truncate">{n.name}</span>
              <AsciiLamp
                className={n.status === 'Ready' ? 'text-status-success' : 'text-status-error'}
                label={`Status: ${n.status}`}
              />
            </div>
            <div className="text-[10px] text-muted-foreground mb-2">
              {n.role} • {n.kubelet_version || 'unknown'}
            </div>
            <div className="space-y-1">
              <div className="flex justify-between text-[10px]">
                <span>CPU requests</span>
                <span>{cpuPct}%</span>
              </div>
              <AsciiBar fraction={cpuPct / 100} cells={26} className="block text-[10px] text-status-info" />
              <div className="flex justify-between text-[10px]">
                <span>Memory requests</span>
                <span>{memPct}%</span>
              </div>
              <AsciiBar fraction={memPct / 100} cells={26} className="block text-[10px] ascii-violet" />
              <div className="flex justify-between text-[10px] pt-1">
                <span>Running pods</span>
                <span>
                  {n.used.pod_count}/{n.allocatable.pods}
                </span>
              </div>
            </div>
          </div>
        ),
      },
      style: {
        width: NODE_WIDTH,
        background: 'hsl(var(--card))',
        border: `1px solid ${nodeRoleColors[n.role] || nodeRoleColors.unknown}`,
        padding: 12,
      },
    })
  })

  const NS_Y = 260
  const NS_WIDTH = 160
  const NS_GAP_X = 24
  const PER_ROW = Math.max(
    1,
    Math.floor((data.nodes.length * (NODE_WIDTH + NODE_GAP_X)) / (NS_WIDTH + NS_GAP_X))
  )
  const visibleNamespaces = data.namespaces.filter((ns) => ns.pod_count > 0)
  visibleNamespaces.forEach((ns, idx) => {
    const row = Math.floor(idx / PER_ROW)
    const col = idx % PER_ROW
    const failedCount = ns.pod_phases.Failed ?? 0
    const pendingCount = ns.pod_phases.Pending ?? 0
    const runningCount = ns.pod_phases.Running ?? 0
    const colorBorder =
      failedCount > 0
        ? phaseColors.Failed
        : pendingCount > 0
          ? phaseColors.Pending
          : phaseColors.Running

    flowNodes.push({
      id: `ns:${ns.name}`,
      type: 'default',
      position: { x: col * (NS_WIDTH + NS_GAP_X), y: NS_Y + row * 110 },
      data: {
        label: (
          <div className="text-left text-xs">
            <div className="font-semibold truncate mb-1">{ns.name}</div>
            <div className="text-[10px] text-muted-foreground space-y-0.5">
              <div>
                {ns.pod_count} pods • {ns.deployment_count} deploys
              </div>
              <div className="flex flex-wrap gap-x-2">
                {runningCount > 0 && <span className="text-green-500">{runningCount} running</span>}
                {pendingCount > 0 && <span className="text-amber-500">{pendingCount} pending</span>}
                {failedCount > 0 && <span className="text-red-500">{failedCount} failed</span>}
              </div>
            </div>
          </div>
        ),
      },
      style: {
        width: NS_WIDTH,
        background: 'hsl(var(--card))',
        border: `1px solid ${colorBorder}`,
        padding: 8,
      },
    })
  })

  const nsToNodes = new Map<string, Set<string>>()
  for (const p of data.pods) {
    if (!p.node) continue
    const set = nsToNodes.get(p.namespace) ?? new Set<string>()
    set.add(p.node)
    nsToNodes.set(p.namespace, set)
  }
  for (const [ns, nodeNames] of nsToNodes) {
    if (!visibleNamespaces.find((v) => v.name === ns)) continue
    for (const nName of nodeNames) {
      flowEdges.push({
        id: `${ns}->${nName}`,
        source: `ns:${ns}`,
        target: `node:${nName}`,
        style: { stroke: 'var(--ascii-dim)', strokeWidth: 1 },
      })
    }
  }

  return { nodes: flowNodes, edges: flowEdges }
}

export function TopologyCanvas() {
  const [data, setData] = useState<TopologyResponse | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [loading, setLoading] = useState(true)
  const [refreshing, setRefreshing] = useState(false)
  const [selectedNode, setSelectedNode] = useState<string | null>(null)
  const [selectedPod, setSelectedPod] = useState<{ namespace: string; name: string } | null>(null)

  const load = useCallback(async (silent = false) => {
    if (!silent) setLoading(true)
    setRefreshing(true)
    try {
      const fresh = await fetchTopology()
      setData(fresh)
      setError(null)
    } catch (e) {
      if (e instanceof TopologyFetchError && (e.status === 401 || e.status === 403)) {
        setData(null)
        setSelectedNode(null)
        setSelectedPod(null)
      }
      setError(e instanceof Error ? e.message : 'Failed to load topology')
    } finally {
      setLoading(false)
      setRefreshing(false)
    }
  }, [])

  useEffect(() => {
    load()
    const id = setInterval(() => load(true), POLL_INTERVAL_MS)
    return () => clearInterval(id)
  }, [load])

  const graph = useMemo<CanvasGraph>(
    () => (data ? buildGraph(data) : { nodes: [], edges: [] }),
    [data]
  )
  const unscheduledPods = useMemo(
    () => data?.pods.filter((pod) => pod.phase === 'Pending' && !pod.node) ?? [],
    [data]
  )

  const handleNodeClick = useCallback<NodeMouseHandler>((_, node) => {
    if (node.id.startsWith('node:')) {
      setSelectedNode(node.id.slice('node:'.length))
    }
  }, [])

  if (loading && !data) {
    return (
      <div className="flex justify-center py-12">
        <Spinner size="md" />
      </div>
    )
  }

  if (error && !data) {
    return (
      <div className="space-y-3">
        <EmptyState kind="failed" title="Topology unavailable" description={error} />
        <Button variant="outline" onClick={() => load()} disabled={refreshing}>
          Try again
        </Button>
      </div>
    )
  }

  if (!data || graph.nodes.length === 0) {
    return (
      <EmptyState
        title="No topology data"
        description="Cluster returned no nodes."
      />
    )
  }

  return (
    <div className="h-full flex flex-col gap-3">
      <div className="flex flex-wrap items-center gap-3 rounded-md border border-border bg-card/30 p-3">
        <div className="flex items-center gap-2 text-sm">
          <Server className="size-4 text-muted-foreground" />
          <span className="font-medium">{data.totals.nodes}</span>
          <span className="text-muted-foreground">nodes</span>
        </div>
        <div className="flex items-center gap-2 text-sm">
          <Box className="size-4 text-muted-foreground" />
          <span className="font-medium">{data.totals.pods}</span>
          <span className="text-muted-foreground">pods</span>
        </div>
        <div className="flex items-center gap-2 text-sm">
          <Network className="size-4 text-muted-foreground" />
          <span className="font-medium">{data.totals.services}</span>
          <span className="text-muted-foreground">services</span>
        </div>
        <div className="flex items-center gap-2 text-sm">
          <Cpu className="size-4 text-muted-foreground" />
          <span className="font-mono text-xs">
            {data.display.cpu_used} / {data.display.cpu_capacity}
          </span>
        </div>
        <div className="flex items-center gap-2 text-sm">
          <HardDrive className="size-4 text-muted-foreground" />
          <span className="font-mono text-xs">
            {data.display.memory_used} / {data.display.memory_capacity}
          </span>
        </div>
        <div className="ml-auto flex items-center gap-3">
          <Badge variant="secondary" className="font-mono text-xs">
            synced {formatRelative(data.synced_at)}
          </Badge>
          <Button
            size="sm"
            variant="outline"
            onClick={() => load()}
            disabled={refreshing}
            aria-label="Refresh topology"
          >
            <RefreshIcon spinning={refreshing} className="mr-1" />
            Refresh
          </Button>
        </div>
      </div>

      {error && (
        <div className="rounded-md border border-amber-500/40 bg-amber-500/10 px-3 py-2 text-xs text-amber-400">
          Last refresh failed: {error}. Showing cached data.
        </div>
      )}

      <p className="text-xs text-muted-foreground">
        CPU and memory show regular-container requests for running pods, not live utilization
        or complete scheduler reservations. Pending pods and init containers are excluded.
      </p>

      {unscheduledPods.length > 0 && (
        <section aria-label="Unscheduled pods" className="rounded-md border border-border p-3">
          <p className="mb-2 text-xs font-medium">
            Pending pods awaiting node assignment: {unscheduledPods.length}
          </p>
          <div className="flex max-h-28 flex-wrap gap-2 overflow-y-auto">
            {unscheduledPods.map((pod) => (
              <Button
                key={`${pod.namespace}/${pod.name}`}
                variant="outline"
                size="sm"
                onClick={() => setSelectedPod({ namespace: pod.namespace, name: pod.name })}
              >
                {pod.namespace}/{pod.name}
              </Button>
            ))}
          </div>
        </section>
      )}

      <div className="flex-1 rounded-lg border border-border overflow-hidden">
        <ReactFlow colorMode="dark" nodes={graph.nodes} edges={graph.edges} fitView onNodeClick={handleNodeClick}>
          <Background />
          <Controls />
        </ReactFlow>
      </div>

      <TopologyNodeDrawer
        nodeName={selectedNode}
        topology={data}
        onClose={() => setSelectedNode(null)}
        onSelectPod={(ns, name) => {
          setSelectedNode(null)
          setSelectedPod({ namespace: ns, name })
        }}
      />
      <TopologyPodDrawer
        pod={selectedPod}
        topology={data}
        onClose={() => setSelectedPod(null)}
      />
    </div>
  )
}
