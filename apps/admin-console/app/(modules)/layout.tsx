'use client'

import { useAuth } from '@/contexts/AuthContext'
import { useRouter } from 'next/navigation'
import { useEffect } from 'react'
import { AdminHeader } from '@/components/admin-shell/header'
import { Sidebar } from '@/components/admin-shell/sidebar'
import { Button } from "@enclii/ui-components/button"
import { AsciiScene } from '@/components/ascii-art/ascii-scene'

export default function ModulesLayout({
  children,
}: {
  children: React.ReactNode
}) {
  const { isLoading, isAuthenticated, error } = useAuth()
  const router = useRouter()

  useEffect(() => {
    if (!isLoading && !isAuthenticated) {
      router.push('/login')
    }
  }, [isLoading, isAuthenticated, router])

  if (isLoading) {
    return (
      <div className="min-h-screen flex items-center justify-center">
        <div role="status" className="w-full max-w-xl px-4 text-center">
          <AsciiScene show="amber" train="waiting" className="mb-6" />
          <p className="text-sm text-muted-foreground">Initializing Admin</p>
        </div>
      </div>
    )
  }

  if (error) {
    return (
      <div className="min-h-screen flex items-center justify-center p-4">
        <div className="w-full max-w-xl text-center">
          <AsciiScene show="red" train className="mb-8" />
          <h1 className="text-xl font-semibold text-foreground mb-2">Access Denied</h1>
          <p className="text-muted-foreground mb-4">{error}</p>
          <Button variant="outline" onClick={() => router.push('/login')}>
            Return to Login
          </Button>
        </div>
      </div>
    )
  }

  return (
    <div className="min-h-screen bg-background">
      <AdminHeader />
      <div className="flex">
        <Sidebar />
        <main className="flex-1 p-3 sm:p-6 min-w-0">{children}</main>
      </div>
    </div>
  )
}
