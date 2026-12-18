import { useId, useState, type FormEvent, type MouseEvent } from 'react';
import { Crosshair, ExternalLink, Columns2, SplitSquareHorizontal } from 'lucide-react';
import type { RunArtifact } from '../gen/converge/v1/studio_pb.js';
import { bytesToBase64, isSafeHttpUrl } from '../api/client.js';

export interface AnnotateScreenshotInput {
  missionId: string;
  workflowId: string;
  anchorRef: string;
  body: string;
  alsoSteer: boolean;
  expectedHeadSha: string;
}

export interface VisualComparatorProps {
  workflowId: string;
  missionId?: string;
  previewUrl?: string;
  expectedHeadSha?: string;
  designSpecArtifact?: RunArtifact;
  previewArtifact?: RunArtifact;
  canSteerTask?: boolean;
  loading: boolean;
  onAnnotateScreenshot?: (input: AnnotateScreenshotInput) => Promise<void>;
}

function isRaster(art?: RunArtifact): art is RunArtifact {
  return Boolean(art && (art.contentType === 'image/png' || art.contentType === 'image/webp'));
}

export function VisualComparator({
  workflowId,
  missionId = '',
  previewUrl = '',
  expectedHeadSha = '',
  designSpecArtifact,
  previewArtifact,
  canSteerTask = false,
  loading,
  onAnnotateScreenshot,
}: VisualComparatorProps) {
  const [compareMode, setCompareMode] = useState<'side-by-side' | 'split'>('side-by-side');
  const [splitPct, setSplitPct] = useState(50);
  const [pinX, setPinX] = useState(50);
  const [pinY, setPinY] = useState(50);
  const [pinPlaced, setPinPlaced] = useState(false);
  const [noteBody, setNoteBody] = useState('');
  const [alsoSteer, setAlsoSteer] = useState(false);

  const ids = {
    splitSlider: useId(),
    pinXInput: useId(),
    pinYInput: useId(),
    noteInput: useId(),
    steerCheck: useId(),
  };

  const hasDesign = isRaster(designSpecArtifact);
  const hasPreview = isRaster(previewArtifact);
  const previewSrc = hasPreview
    ? `data:${previewArtifact.contentType};base64,${bytesToBase64(previewArtifact.data)}`
    : '';
  const designSrc = hasDesign
    ? `data:${designSpecArtifact.contentType};base64,${bytesToBase64(designSpecArtifact.data)}`
    : '';

  const artifactKey = previewArtifact?.artifactId || 'preview';
  const anchorRef = `${artifactKey}@x=${pinX},y=${pinY}`;

  function handleImageClick(e: MouseEvent<HTMLDivElement>) {
    const rect = e.currentTarget.getBoundingClientRect();
    if (rect.width <= 0 || rect.height <= 0) return;
    const x = Math.max(0, Math.min(100, Math.round(((e.clientX - rect.left) / rect.width) * 100)));
    const y = Math.max(0, Math.min(100, Math.round(((e.clientY - rect.top) / rect.height) * 100)));
    setPinX(x);
    setPinY(y);
    setPinPlaced(true);
  }

  async function handleSubmitAnnotation(e: FormEvent) {
    e.preventDefault();
    if (!onAnnotateScreenshot || !noteBody.trim()) return;
    await onAnnotateScreenshot({
      missionId,
      workflowId,
      anchorRef,
      body: noteBody.trim(),
      alsoSteer: alsoSteer && canSteerTask,
      expectedHeadSha,
    });
    setNoteBody('');
  }

  return (
    <section aria-label="Visual comparator and screenshot annotation" className="card" style={{ marginBlockStart: '0.75rem' }}>
      <div className="filters-row">
        <h3 className="section-heading">Visual Comparator</h3>
        <div className="action-row">
          <button
            type="button"
            className={compareMode === 'side-by-side' ? 'btn btn-primary' : 'btn'}
            aria-pressed={compareMode === 'side-by-side'}
            onClick={() => setCompareMode('side-by-side')}
          >
            <Columns2 size={16} aria-hidden="true" /> Side-by-Side
          </button>
          <button
            type="button"
            className={compareMode === 'split' ? 'btn btn-primary' : 'btn'}
            aria-pressed={compareMode === 'split'}
            onClick={() => setCompareMode('split')}
          >
            <SplitSquareHorizontal size={16} aria-hidden="true" /> Split
          </button>
          {isSafeHttpUrl(previewUrl) ? (
            <a href={previewUrl} target="_blank" rel="noopener noreferrer" className="btn">
              Open Live Preview ↗ <ExternalLink size={14} aria-hidden="true" />
            </a>
          ) : null}
        </div>
      </div>

      {compareMode === 'split' && hasDesign && hasPreview ? (
        <div>
          <div className="field" style={{ maxInlineSize: '18rem', marginBlockEnd: '0.5rem' }}>
            <label htmlFor={ids.splitSlider}>Split Position ({splitPct}%)</label>
            <input
              id={ids.splitSlider}
              type="range"
              min={10}
              max={90}
              value={splitPct}
              onChange={(e) => setSplitPct(Number(e.target.value))}
            />
          </div>
          <div className="split-frame">
            <img
              className="artifact-img"
              src={previewSrc}
              alt={`${previewArtifact.name || previewArtifact.artifactId} preview render for ${workflowId}`}
            />
            <div className="split-overlay" style={{ inlineSize: `${splitPct}%` }}>
              <img
                className="artifact-img"
                src={designSrc}
                alt={`${designSpecArtifact.name || designSpecArtifact.artifactId} pinned design spec`}
              />
            </div>
          </div>
        </div>
      ) : (
        <div className="comparator-grid">
          <div className="card">
            <h4 className="section-heading">Design Spec</h4>
            {hasDesign ? (
              <figure style={{ margin: 0 }}>
                <img
                  className="artifact-img"
                  src={designSrc}
                  alt={`${designSpecArtifact.name || designSpecArtifact.artifactId} pinned design spec`}
                />
                <figcaption className="field-hint">
                  {designSpecArtifact.name} ({designSpecArtifact.contentType})
                </figcaption>
              </figure>
            ) : (
              <p className="field-hint">
                No Design Spec raster pinned yet. Attach a PNG or WebP Design Spec in Missions Sources to compare visually.
              </p>
            )}
          </div>

          <div className="card">
            <h4 className="section-heading">Preview Capture</h4>
            {hasPreview ? (
              <figure style={{ margin: 0 }}>
                <div className="comparator-stage" onClick={handleImageClick}>
                  <img
                    className="artifact-img"
                    src={previewSrc}
                    alt={`${previewArtifact.name || previewArtifact.artifactId} screenshot for run ${workflowId}`}
                  />
                  {pinPlaced ? (
                    <span
                      className="comparator-pin"
                      aria-hidden="true"
                      style={{ left: `${pinX}%`, top: `${pinY}%` }}
                    />
                  ) : null}
                </div>
                <figcaption className="field-hint">
                  {previewArtifact.name} ({previewArtifact.contentType}, SHA-256: {previewArtifact.sha256 || 'n/a'})
                </figcaption>
              </figure>
            ) : (
              <p className="field-hint">Load a PNG or WebP artifact above to inspect and annotate coordinates.</p>
            )}
          </div>
        </div>
      )}

      {onAnnotateScreenshot ? (
        <form onSubmit={(e) => void handleSubmitAnnotation(e)} className="card" style={{ marginBlockStart: '0.75rem' }}>
          <h4 className="section-heading">Click-to-Annotate Steering</h4>
          <p className="field-hint">
            Click the preview image or enter percentage coordinates below to anchor feedback at <code>{anchorRef}</code>.
          </p>
          <div className="form-grid">
            <div className="field">
              <label htmlFor={ids.pinXInput}>Pin X (%)</label>
              <input
                id={ids.pinXInput}
                type="number"
                min={0}
                max={100}
                value={pinX}
                onChange={(e) => {
                  setPinX(Math.max(0, Math.min(100, Number(e.target.value) || 0)));
                  setPinPlaced(true);
                }}
              />
            </div>
            <div className="field">
              <label htmlFor={ids.pinYInput}>Pin Y (%)</label>
              <input
                id={ids.pinYInput}
                type="number"
                min={0}
                max={100}
                value={pinY}
                onChange={(e) => {
                  setPinY(Math.max(0, Math.min(100, Number(e.target.value) || 0)));
                  setPinPlaced(true);
                }}
              />
            </div>
            <div className="field" style={{ alignSelf: 'end' }}>
              <button
                type="button"
                className="btn"
                onClick={() => setPinPlaced(true)}
              >
                <Crosshair size={16} aria-hidden="true" /> Place Pin
              </button>
            </div>
          </div>

          <div className="field" style={{ marginBlockStart: '0.75rem' }}>
            <label htmlFor={ids.noteInput}>Screenshot Annotation / Fix Note</label>
            <input
              id={ids.noteInput}
              type="text"
              value={noteBody}
              onChange={(e) => setNoteBody(e.target.value)}
              placeholder="Align primary button spacing to match design spec..."
              required
            />
          </div>

          <div className="action-row" style={{ marginBlockStart: '0.75rem' }}>
            <label htmlFor={ids.steerCheck} className="checkbox-field">
              <input
                id={ids.steerCheck}
                type="checkbox"
                checked={alsoSteer}
                disabled={!canSteerTask}
                onChange={(e) => setAlsoSteer(e.target.checked)}
              />
              Also steer active task
            </label>
            <button type="submit" className="btn btn-primary" disabled={loading || !noteBody.trim()}>
              Annotate Screenshot
            </button>
          </div>
        </form>
      ) : null}
    </section>
  );
}
