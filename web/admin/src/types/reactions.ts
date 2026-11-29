export interface ReadLaterItem {
  contentId: number
  slug: string
  title: string
  excerpt: string
  imageUrl: string
  language: string
  postType: string
  markedAt: string
}

export interface ReadLaterListResponse {
  data: ReadLaterItem[]
  meta: {
    pagination: {
      nextCursor?: string
      hasMore: boolean
    }
  }
}

export interface ReactionsConfig {
  enabled: boolean
  clap: boolean
  readLater: boolean
  maxClaps: number
  showCounts: boolean
}
