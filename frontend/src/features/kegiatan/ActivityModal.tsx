import { useState, useRef, useEffect, useCallback } from 'react'
import {
  CommunityActivity,
  CommunityAdditionalLink,
  CommunityOrganizerContact,
  BannerStyleConfig,
  apiCreateActivity,
  apiUpdateActivity,
  getSessionPair,
} from '@/app/api'
import { BannerStyleEditor, computeNeonGradient } from '@/components/BannerStyleEditor'
import {
  AdditionalLinksEditor,
  CopyScheduleButton,
  ExpandableDescriptionField,
  GpsLocationPickerField,
  OrganizerContactsEditor,
  PublishScheduleSection,
  formatLocalDateTimeInput,
  type GpsLocationValue,
  validateAdditionalLinks,
  validateOrganizerContacts,
} from '@/components/CommunityFormExtras'
import { isSnapshotDirty, useUnsavedChangesGuard } from '@/hooks/useUnsavedChangesGuard'

interface ActivityModalProps {
  activity?: CommunityActivity | null
  onClose: () => void
  onSuccess: () => void
}

export function ActivityModal({ activity, onClose, onSuccess }: ActivityModalProps) {
  const isEditing = !!activity
  const initialStyleConfig = useRef<BannerStyleConfig>(
    activity?.style_config || {
      version: 1,
      background_type: activity?.poster_url ? 'image' : 'color',
      background_color: '#00F0FF',
      gradient: computeNeonGradient('#00F0FF'),
      image: activity?.poster_url
        ? { url: activity.poster_url, crop: { x: 0, y: 0, width: 1, height: 1 }, zoom: 1 }
        : null,
      show_detail: true,
    }
  ).current

  const [title, setTitle] = useState(activity?.title || '')
  const [description, setDescription] = useState(activity?.description || '')
  const [startsAt, setStartsAt] = useState(
    formatLocalDateTimeInput(activity?.starts_at)
  )
  const [endsAt, setEndsAt] = useState(
    formatLocalDateTimeInput(activity?.ends_at)
  )
  const [publishStartsAt, setPublishStartsAt] = useState(
    formatLocalDateTimeInput(activity?.publish_starts_at)
  )
  const [publishEndsAt, setPublishEndsAt] = useState(
    formatLocalDateTimeInput(activity?.publish_ends_at)
  )
  const [location, setLocation] = useState(activity?.location || '')
  const [gpsLocation, setGpsLocation] = useState<GpsLocationValue>({
    latitude: activity?.location_latitude ?? null,
    longitude: activity?.location_longitude ?? null,
    address: activity?.location_address ?? null,
  })
  const [additionalLinks, setAdditionalLinks] = useState<CommunityAdditionalLink[]>(
    activity?.additional_links ? activity.additional_links.map((l) => ({ ...l })) : [],
  )
  const [organizerContacts, setOrganizerContacts] = useState<CommunityOrganizerContact[]>(
    activity?.organizer_contacts ? activity.organizer_contacts.map((c) => ({ ...c })) : [],
  )
  const [descExpanded, setDescExpanded] = useState(false)
  const [organizer, setOrganizer] = useState(activity?.organizer || '')
  const [styleConfig, setStyleConfig] = useState<BannerStyleConfig | null>(initialStyleConfig)
  const [showOnBanner, setShowOnBanner] = useState(activity?.show_on_banner ?? true)
  const [publishNow, setPublishNow] = useState(activity?.publication_status === 'published')
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const initialSnapshot = useRef({
    title: activity?.title || '',
    description: activity?.description || '',
    startsAt: formatLocalDateTimeInput(activity?.starts_at),
    endsAt: formatLocalDateTimeInput(activity?.ends_at),
    publishStartsAt: formatLocalDateTimeInput(activity?.publish_starts_at),
    publishEndsAt: formatLocalDateTimeInput(activity?.publish_ends_at),
    location: activity?.location || '',
    gpsLocation: {
      latitude: activity?.location_latitude ?? null,
      longitude: activity?.location_longitude ?? null,
      address: activity?.location_address ?? null,
    },
    additionalLinks: activity?.additional_links ? activity.additional_links.map((l) => ({ ...l })) : [],
    organizerContacts: activity?.organizer_contacts ? activity.organizer_contacts.map((c) => ({ ...c })) : [],
    organizer: activity?.organizer || '',
    showOnBanner: activity?.show_on_banner ?? true,
    publishNow: activity?.publication_status === 'published',
    styleConfig: initialStyleConfig,
  }).current

  const isDirty = isSnapshotDirty(
    {
      title,
      description,
      startsAt,
      endsAt,
      publishStartsAt,
      publishEndsAt,
      location,
      gpsLocation,
      additionalLinks,
      organizerContacts,
      organizer,
      showOnBanner,
      publishNow,
      styleConfig,
    },
    initialSnapshot,
  )

  const { guardedClose, exitAfterSave, confirmModal } = useUnsavedChangesGuard({
    isDirty,
    isSaving: saving,
    active: true,
  })

  const handleRequestClose = useCallback(() => {
    void guardedClose(onClose)
  }, [guardedClose, onClose])

  useEffect(() => {
    const handleKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault()
        handleRequestClose()
      }
    }
    document.addEventListener('keydown', handleKeyDown)
    return () => document.removeEventListener('keydown', handleKeyDown)
  }, [handleRequestClose])

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!title.trim() || !startsAt) {
      setError('Judul dan waktu mulai wajib diisi')
      return
    }
    if (publishStartsAt && publishEndsAt) {
      if (new Date(publishEndsAt).getTime() <= new Date(publishStartsAt).getTime()) {
        setError('Selesai Publikasi harus lebih besar dari Mulai Publikasi')
        return
      }
    }

    const { normalized: validLinks, error: linksError } = validateAdditionalLinks(additionalLinks)
    if (linksError) {
      setError(linksError)
      return
    }
    const { normalized: validContacts, error: contactsError } =
      validateOrganizerContacts(organizerContacts)
    if (contactsError) {
      setError(contactsError)
      return
    }

    const session = getSessionPair()
    if (!session?.accessToken) return

    setSaving(true)
    setError(null)

    try {
      const finalPoster =
        styleConfig?.background_type === 'image' && styleConfig.image?.url
          ? styleConfig.image.url
          : null

      const hasGps = gpsLocation.latitude != null && gpsLocation.longitude != null
      const payload: any = {
        title: title.trim(),
        description: description.trim() || null,
        poster_url: finalPoster,
        starts_at: new Date(startsAt).toISOString(),
        ends_at: endsAt ? new Date(endsAt).toISOString() : null,
        publish_starts_at: publishStartsAt ? new Date(publishStartsAt).toISOString() : null,
        publish_ends_at: publishEndsAt ? new Date(publishEndsAt).toISOString() : null,
        location: location.trim() || null,
        location_latitude: hasGps ? gpsLocation.latitude : null,
        location_longitude: hasGps ? gpsLocation.longitude : null,
        location_address: hasGps && gpsLocation.address?.trim() ? gpsLocation.address.trim() : null,
        additional_links: validLinks,
        organizer: organizer.trim() || null,
        organizer_contacts: validContacts,
        show_on_banner: showOnBanner,
        style_config: styleConfig,
      }

      if (isEditing) {
        await apiUpdateActivity(session.accessToken, activity.id, payload)
      } else {
        payload.publish_now = publishNow
        await apiCreateActivity(session.accessToken, payload)
      }

      exitAfterSave(onSuccess)
    } catch (err: any) {
      setError(err?.message || 'Gagal menyimpan kegiatan')
    } finally {
      setSaving(false)
    }
  }

  return (
    <div
      onClick={(e) => {
        if (e.target === e.currentTarget) handleRequestClose()
      }}
      style={{
        position: 'fixed',
        inset: 0,
        backgroundColor: 'rgba(0, 0, 0, 0.6)',
        display: 'flex',
        alignItems: 'center',
        justifyContent: 'center',
        zIndex: 1000,
        padding: 16,
      }}
    >
      <div
        className="sf-card"
        style={{
          width: '100%',
          maxWidth: descExpanded ? 740 : 540,
          maxHeight: '90vh',
          overflowY: 'auto',
          padding: 24,
          borderRadius: 12,
          background: 'var(--sf-surface)',
          backgroundColor: 'var(--sf-surface)',
          color: 'var(--sf-text)',
          border: '1px solid var(--sf-border)',
          boxShadow: 'var(--sf-shadow-md)',
          transition: 'max-width 0.18s ease',
        }}
      >
        <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: 20 }}>
          <h2 style={{ margin: 0, fontSize: 18, fontWeight: 700 }}>
            {isEditing ? 'Ubah Kegiatan' : 'Tambah Kegiatan Baru'}
          </h2>
          <button
            type="button"
            onClick={handleRequestClose}
            disabled={saving}
            aria-label="Tutup"
            style={{ background: 'none', border: 'none', fontSize: 20, cursor: saving ? 'not-allowed' : 'pointer', color: 'var(--sf-text-muted)' }}
          >
            ×
          </button>
        </div>

        {error && (
          <div
            style={{
              padding: '10px 14px',
              borderRadius: 8,
              background: 'rgba(235, 94, 40, 0.12)',
              border: '1px solid rgba(235, 94, 40, 0.3)',
              color: 'var(--sf-danger)',
              fontSize: 13,
              marginBottom: 16,
            }}
          >
            {error}
          </div>
        )}

        <form onSubmit={handleSubmit} style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
          <div>
            <label style={{ display: 'block', fontSize: 13, fontWeight: 600, marginBottom: 6 }}>
              Judul Kegiatan <span style={{ color: 'var(--sf-danger)' }}>*</span>
            </label>
            <input
              type="text"
              value={title}
              onChange={(e) => setTitle(e.target.value)}
              placeholder="Contoh: Kerja Bakti Lingkungan"
              required
              style={{
                width: '100%',
                padding: '10px 12px',
                borderRadius: 8,
                border: '1px solid var(--sf-border)',
                background: 'var(--sf-bg)',
                color: 'var(--sf-text)',
                boxSizing: 'border-box',
              }}
            />
          </div>

          <ExpandableDescriptionField
            id="activity-description"
            label="Deskripsi"
            value={description}
            onChange={setDescription}
            placeholder="Jelaskan detail kegiatan..."
            expanded={descExpanded}
            onToggleExpand={() => setDescExpanded((v) => !v)}
          />

          <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: 12 }}>
            <div>
              <label style={{ display: 'block', fontSize: 13, fontWeight: 600, marginBottom: 6 }}>
                Waktu Mulai <span style={{ color: 'var(--sf-danger)' }}>*</span>
              </label>
              <input
                type="datetime-local"
                className="sf-form-input"
                value={startsAt}
                onChange={(e) => setStartsAt(e.target.value)}
                required
                style={{
                  width: '100%',
                  padding: '10px 12px',
                  borderRadius: 8,
                  border: '1px solid var(--sf-border)',
                  background: 'var(--sf-bg)',
                  color: 'var(--sf-text)',
                  boxSizing: 'border-box',
                }}
              />
            </div>

            <div>
              <label style={{ display: 'block', fontSize: 13, fontWeight: 600, marginBottom: 6 }}>
                Waktu Selesai (Opsional)
              </label>
              <input
                type="datetime-local"
                className="sf-form-input"
                value={endsAt}
                onChange={(e) => setEndsAt(e.target.value)}
                style={{
                  width: '100%',
                  padding: '10px 12px',
                  borderRadius: 8,
                  border: '1px solid var(--sf-border)',
                  background: 'var(--sf-bg)',
                  color: 'var(--sf-text)',
                  boxSizing: 'border-box',
                }}
              />
            </div>
          </div>

          <div>
            <CopyScheduleButton startsAt={startsAt} endsAt={endsAt} />
          </div>

          <div style={{ display: 'grid', gridTemplateColumns: '1fr 1fr', gap: 12 }}>
            <div>
              <label style={{ display: 'block', fontSize: 13, fontWeight: 600, marginBottom: 6 }}>
                Lokasi
              </label>
              <input
                type="text"
                value={location}
                onChange={(e) => setLocation(e.target.value)}
                placeholder="Contoh: Balai Warga"
                style={{
                  width: '100%',
                  padding: '10px 12px',
                  borderRadius: 8,
                  border: '1px solid var(--sf-border)',
                  background: 'var(--sf-bg)',
                  color: 'var(--sf-text)',
                  boxSizing: 'border-box',
                }}
              />
            </div>

            <div>
              <label style={{ display: 'block', fontSize: 13, fontWeight: 600, marginBottom: 6 }}>
                Penyelenggara
              </label>
              <input
                type="text"
                value={organizer}
                onChange={(e) => setOrganizer(e.target.value)}
                placeholder="Contoh: Pengurus RT"
                style={{
                  width: '100%',
                  padding: '10px 12px',
                  borderRadius: 8,
                  border: '1px solid var(--sf-border)',
                  background: 'var(--sf-bg)',
                  color: 'var(--sf-text)',
                  boxSizing: 'border-box',
                }}
              />
            </div>
          </div>

          <PublishScheduleSection
            publishStartsAt={publishStartsAt}
            publishEndsAt={publishEndsAt}
            onChangeStart={setPublishStartsAt}
            onChangeEnd={setPublishEndsAt}
          />

          <OrganizerContactsEditor contacts={organizerContacts} onChange={setOrganizerContacts} />

          <GpsLocationPickerField value={gpsLocation} onChange={setGpsLocation} />

          <AdditionalLinksEditor links={additionalLinks} onChange={setAdditionalLinks} />

          {/* Banner & Poster Style Editor */}
          <BannerStyleEditor
            value={styleConfig}
            onChange={(cfg) => {
              setStyleConfig(cfg)
            }}
            titlePreview={title}
            bodyPreview={description}
            category="activity"
          />

          {/* Options: show on banner & publish now */}
          <div style={{ display: 'flex', flexDirection: 'column', gap: 10, paddingTop: 4 }}>
            <label style={{ display: 'flex', alignItems: 'center', gap: 8, fontSize: 13, cursor: 'pointer' }}>
              <input
                type="checkbox"
                checked={showOnBanner}
                onChange={(e) => setShowOnBanner(e.target.checked)}
              />
              <span>Tampilkan sebagai banner di Beranda</span>
            </label>

            {!isEditing && (
              <label style={{ display: 'flex', alignItems: 'center', gap: 8, fontSize: 13, cursor: 'pointer' }}>
                <input
                  type="checkbox"
                  checked={publishNow}
                  onChange={(e) => setPublishNow(e.target.checked)}
                />
                <span>Publikasikan langsung (dapat dilihat oleh semua warga)</span>
              </label>
            )}
          </div>

          {/* Actions */}
          <div style={{ display: 'flex', justifyContent: 'flex-end', gap: 10, marginTop: 12 }}>
            <button
              type="button"
              className="sf-btn sf-btn-outline"
              onClick={handleRequestClose}
              disabled={saving}
            >
              Batal
            </button>
            <button
              type="submit"
              className="sf-btn sf-btn-primary"
              disabled={saving}
            >
              {saving ? 'Menyimpan...' : isEditing ? 'Simpan Perubahan' : 'Tambah Kegiatan'}
            </button>
          </div>
        </form>
      </div>

      {confirmModal}
    </div>
  )
}
