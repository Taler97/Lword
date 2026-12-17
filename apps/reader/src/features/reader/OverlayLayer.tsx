import type { OverlayGeometry } from '../../domain/overlayGeometry';
import { CANVAS_COLOR_HEX, grammarTagColor } from '../../ui/colors';

export interface GrammarHighlight {
  itemId: string;
  labelIndex: number;
}

interface OverlayLayerProps {
  geometry: OverlayGeometry;
  showL1: boolean;
  showL2: boolean;
  selectedAnnotationId: string | null;
  highlightedLabel: GrammarHighlight | null;
}

/**
 * Two absolutely positioned SVGs over the same transformed stage. Their
 * geometry already lives in unscaled stage coordinates.
 */
export function OverlayLayer({
  geometry,
  showL1,
  showL2,
  selectedAnnotationId,
  highlightedLabel,
}: OverlayLayerProps) {
  const width = Math.max(1, geometry.width);
  const height = Math.max(1, geometry.height);
  return (
    <>
      {showL1 ? (
        <svg
          className="overlay overlay--l1"
          data-testid="l1-overlay"
          width={width}
          height={height}
          viewBox={`0 0 ${width} ${height}`}
          aria-hidden="true"
        >
          {geometry.canvas.map((shape) => {
            const color = CANVAS_COLOR_HEX[shape.color] ?? '#6aa7e8';
            const selected = shape.annotationId === selectedAnnotationId;
            if (shape.kind === 'rect') {
              const strokeWidth = selected ? 2.2 : shape.mode === 'highlight' ? 0.8 : 1.6;
              return (
                <rect
                  key={shape.key}
                  data-annotation-id={shape.annotationId}
                  data-annotation-kind={shape.mode}
                  x={shape.x}
                  y={shape.y}
                  width={Math.max(0, shape.width)}
                  height={Math.max(0, shape.height)}
                  rx={shape.mode === 'circle' ? 8 : 3}
                  fill={shape.mode === 'highlight' ? color : 'none'}
                  fillOpacity={shape.mode === 'highlight' ? 0.28 : undefined}
                  stroke={color}
                  strokeWidth={strokeWidth}
                  strokeOpacity={selected ? 1 : 0.85}
                  className={selected ? 'overlay-shape overlay-shape--selected' : 'overlay-shape'}
                />
              );
            }
            if (shape.kind === 'connector') {
              return (
                <line
                  key={shape.key}
                  data-annotation-id={shape.annotationId}
                  data-annotation-kind="connector"
                  x1={shape.x1}
                  y1={shape.y1}
                  x2={shape.x2}
                  y2={shape.y2}
                  stroke={color}
                  strokeWidth={selected ? 2.4 : 1.6}
                  strokeDasharray="5 3"
                />
              );
            }
            if (shape.kind === 'pen') {
              return (
                <polyline
                  key={shape.key}
                  data-annotation-id={shape.annotationId}
                  data-annotation-kind="pen"
                  points={shape.points.map((point) => `${point.x},${point.y}`).join(' ')}
                  fill="none"
                  stroke={color}
                  strokeWidth={selected ? 2.8 : 2}
                  strokeLinecap="round"
                  strokeLinejoin="round"
                />
              );
            }
            return (
              <g key={shape.key} data-annotation-id={shape.annotationId} data-annotation-kind="note">
                <rect
                  x={shape.x}
                  y={shape.y}
                  width={Math.max(0, shape.width)}
                  height={Math.max(0, shape.height)}
                  rx={4}
                  fill={color}
                  fillOpacity={0.18}
                  stroke={color}
                  strokeWidth={selected ? 2.2 : 1.2}
                />
                <rect
                  x={shape.x + shape.width - 20}
                  y={shape.y + 3}
                  width={15}
                  height={15}
                  rx={4}
                  fill={color}
                />
                <text
                  x={shape.x + shape.width - 12.5}
                  y={shape.y + 14}
                  textAnchor="middle"
                  fontSize={10}
                  fill="#ffffff"
                >
                  笔
                </text>
              </g>
            );
          })}
        </svg>
      ) : null}
      {showL2 ? (
        <svg
          className="overlay overlay--l2"
          data-testid="l2-overlay"
          width={width}
          height={height}
          viewBox={`0 0 ${width} ${height}`}
          aria-hidden="true"
        >
          {geometry.grammar.map((shape) => {
            const active =
              highlightedLabel !== null &&
              highlightedLabel.itemId === shape.itemId &&
              highlightedLabel.labelIndex === shape.labelIndex;
            const color = grammarTagColor(shape.tag);
            return (
              <rect
                key={shape.key}
                data-item-id={shape.itemId}
                data-label-index={shape.labelIndex}
                data-tag={shape.tag}
                data-active={active ? 'true' : 'false'}
                className={active ? 'grammar-shape grammar-shape--active' : 'grammar-shape'}
                x={shape.x}
                y={shape.y}
                width={Math.max(0, shape.width)}
                height={Math.max(0, shape.height)}
                rx={3}
                fill={color}
                fillOpacity={active ? 0.34 : 0.11}
                stroke={color}
                strokeWidth={active ? 2 : 0.9}
              />
            );
          })}
        </svg>
      ) : null}
    </>
  );
}
