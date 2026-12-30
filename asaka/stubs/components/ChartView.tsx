import { useId, useState, type ReactNode } from 'react';

import { useFormat } from '@/lib/format';
import { useI18n } from '@/lib/i18n';

export type ChartType = 'line' | 'bar' | 'area' | 'pie' | 'doughnut' | 'scatter' | 'bubble' | 'radar' | 'polarArea';
export type ChartPoint = { x: number; y: number; r?: number; label?: string };
export type ChartDataset = {
    label: string;
    data: (number | null)[] | null;
    color?: string;
    points?: ChartPoint[] | null;
};
export type ChartData = {
    labels: string[] | null;
    datasets: ChartDataset[] | null;
    x_label?: string;
    y_label?: string;
};

const PALETTE = ['#06b6d4', '#6366f1', '#10b981', '#f59e0b', '#f43f5e', '#8b5cf6'];
const color = (series: ChartDataset, i: number) => series.color || PALETTE[i % PALETTE.length];
const numeric = (v: number | null | undefined): v is number => typeof v === 'number' && Number.isFinite(v);
const ticks = (min: number, max: number) => [min, (min + max) / 2, max];
function extent(values: number[], padded = false): [number, number] {
    let min = 0,
        max = 0;
    for (const value of values) {
        min = Math.min(min, value);
        max = Math.max(max, value);
    }
    if (!padded && !Number.isFinite(max - min)) return [-Number.MAX_VALUE / 2, Number.MAX_VALUE / 2];
    if (padded && values.length) {
        min = values[0];
        max = values[0];
        for (const value of values) {
            min = Math.min(min, value);
            max = Math.max(max, value);
        }
        const span = max - min;
        if (!Number.isFinite(span)) return [-Number.MAX_VALUE / 2, Number.MAX_VALUE / 2];
        const pad = (span || Math.abs(max) || 1) * 0.05;
        // Padding never pushes a scale of non-negative values below zero.
        const lo = min >= 0 ? Math.max(0, min - pad) : min - pad,
            hi = max + pad;
        return [Number.isFinite(lo) ? lo : min, Number.isFinite(hi) ? hi : max];
    }
    if (max === min) max = min + 1;
    return [min, max];
}
function wedge(cx: number, cy: number, radius: number, start: number, end: number, inner = 0): string {
    const point = (r: number, a: number) => `${cx + Math.cos(a) * r},${cy + Math.sin(a) * r}`;
    const mid = (start + end) / 2;
    const outer = `M${point(radius, start)} A${radius},${radius} 0 0 1 ${point(radius, mid)} A${radius},${radius} 0 0 1 ${point(radius, end)}`;
    return inner > 0
        ? `${outer} L${point(inner, end)} A${inner},${inner} 0 0 0 ${point(inner, mid)} A${inner},${inner} 0 0 0 ${point(inner, start)} Z`
        : `${outer} L${cx},${cy} Z`;
}

// A chart without widget chrome, also usable by other consumers of ChartData.
export function ChartView({
    chart,
    chartType = 'bar',
    title = '',
}: {
    chart: ChartData;
    chartType?: ChartType | string;
    title?: string;
}) {
    const { t, tLabel } = useI18n();
    const fmt = useFormat();
    const [showData, setShowData] = useState(false);
    const tableId = useId();
    const number = (v: number | null | undefined) => (numeric(v) ? fmt.number(v, { maximumFractionDigits: 3 }) : '—');
    // Axis ticks get as few decimals as the scale needs ("27,641", not "27,641.75").
    const tick = (v: number, lo: number, hi: number) => {
        const span = Math.abs(hi - lo);
        return fmt.number(v, { maximumFractionDigits: span >= 20 ? 0 : span >= 2 ? 1 : 3 });
    };
    const labels = chart.labels ?? [];
    const datasets = chart.datasets ?? [];
    const pointChart = chartType === 'scatter' || chartType === 'bubble';
    const radial = chartType === 'pie' || chartType === 'doughnut' || chartType === 'polarArea';
    const points = datasets.map((ds) => (ds.points ?? []).filter((p) => numeric(p.x) && numeric(p.y)));
    const summary = t(pointChart ? 'chartPointSummary' : 'chartSummary', {
        type: t(`chartType_${chartType}`),
        series: radial ? Math.min(1, datasets.length) : datasets.length,
        count: pointChart ? points.reduce((n, ps) => n + ps.length, 0) : labels.length,
    });
    const markTitle = (label: string, ds: ChartDataset, value: number | null | undefined) =>
        `${tLabel(label)} — ${tLabel(ds.label)}: ${number(value)}`;
    const first = datasets[0];
    let drawing: ReactNode;
    let height = 260;
    const left = 65,
        right = 475,
        top = 25,
        bottom = 205;
    const values = datasets.flatMap((ds) => labels.map((_, i) => ds.data?.[i]).filter(numeric));
    const [min, max] = extent(values);
    const y = (v: number) => bottom - ((v / 2 - min / 2) / (max / 2 - min / 2)) * (bottom - top);
    const categoryX = (i: number) =>
        labels.length <= 1 ? (left + right) / 2 : left + (i / (labels.length - 1)) * (right - left);
    const axisTitles = (
        <>
            {chart.x_label && (
                <text x={(left + right) / 2} y={253} textAnchor="middle">
                    {tLabel(chart.x_label)}
                </text>
            )}
            {chart.y_label && (
                <text transform="translate(13 115) rotate(-90)" textAnchor="middle">
                    {tLabel(chart.y_label)}
                </text>
            )}
        </>
    );
    const yAxis = (
        <>
            {ticks(min, max).map((v, i) => (
                <g key={i}>
                    <line x1={left} x2={right} y1={y(v)} y2={y(v)} stroke="currentColor" opacity="0.12" />
                    <text x={left - 8} y={y(v) + 4} textAnchor="end">
                        {tick(v, min, max)}
                    </text>
                </g>
            ))}
            <line x1={left} x2={right} y1={y(0)} y2={y(0)} stroke="currentColor" opacity="0.4" />
        </>
    );

    if (pointChart) {
        const all = points.flat();
        const [xmin, xmax] = extent(
            all.map((p) => p.x),
            true,
        );
        const [ymin, ymax] = extent(
            all.map((p) => p.y),
            true,
        );
        const px = (v: number) => left + ((v / 2 - xmin / 2) / (xmax / 2 - xmin / 2)) * (right - left);
        const py = (v: number) => bottom - ((v / 2 - ymin / 2) / (ymax / 2 - ymin / 2)) * (bottom - top);
        const maxR = all.reduce((max, p) => Math.max(max, numeric(p.r) ? Math.max(0, p.r) : 0), 0);
        drawing = (
            <>
                <path d={`M${left},${top} V${bottom} H${right}`} fill="none" stroke="currentColor" opacity="0.4" />
                {ticks(xmin, xmax).map((v, i) => (
                    <text key={i} x={px(v)} y={bottom + 18} textAnchor="middle">
                        {tick(v, xmin, xmax)}
                    </text>
                ))}
                {ticks(ymin, ymax).map((v, i) => (
                    <text key={i} x={left - 8} y={py(v) + 4} textAnchor="end">
                        {tick(v, ymin, ymax)}
                    </text>
                ))}
                {points.map((ps, d) =>
                    ps.map((p, i) => {
                        const size = numeric(p.r) ? Math.max(0, p.r) : 0;
                        const radius = chartType === 'bubble' && maxR > 0 ? 4 + 20 * Math.sqrt(size / maxR) : 4;
                        return (
                            <circle
                                key={`${d}-${i}`}
                                cx={px(p.x)}
                                cy={py(p.y)}
                                r={radius}
                                fill={color(datasets[d], d)}
                                fillOpacity="0.7"
                            >
                                <title>{`${tLabel(p.label || datasets[d].label)}: (${number(p.x)}, ${number(p.y)}${chartType === 'bubble' ? `, ${number(size)}` : ''})`}</title>
                            </circle>
                        );
                    }),
                )}
                {axisTitles}
            </>
        );
    } else if (radial) {
        const data = labels.map((_, i) => Math.max(0, first?.data?.[i] ?? 0));
        const total = data.reduce((a, b) => a + b, 0) || 1;
        const peak = data.reduce((max, value) => Math.max(max, value), 0) || 1;
        let cumulative = -Math.PI / 2;
        drawing = data.map((v, i) => {
            const angle = chartType === 'polarArea' ? (2 * Math.PI) / (labels.length || 1) : (v / total) * 2 * Math.PI;
            const start = cumulative;
            cumulative += angle;
            if (v <= 0) return null;
            const radius = chartType === 'polarArea' ? (v / peak) * 105 : 105;
            return (
                <path
                    key={i}
                    d={wedge(260, 130, radius, start, cumulative, chartType === 'doughnut' ? 65 : 0)}
                    fill={PALETTE[i % PALETTE.length]}
                >
                    <title>{markTitle(labels[i], first, first.data?.[i])}</title>
                </path>
            );
        });
    } else if (chartType === 'radar') {
        const peak = values.reduce((max, value) => Math.max(max, value), 0) || 1;
        const xy = (i: number, radius: number) => {
            const a = (i / (labels.length || 1)) * Math.PI * 2 - Math.PI / 2;
            return { x: 260 + Math.cos(a) * radius, y: 130 + Math.sin(a) * radius };
        };
        const polygon = (radius: number) =>
            labels
                .map((_, i) => {
                    const p = xy(i, radius);
                    return `${p.x},${p.y}`;
                })
                .join(' ');
        drawing = (
            <>
                {[1, 2, 3, 4].map((r) => (
                    <polygon key={r} points={polygon(r * 24)} fill="none" stroke="currentColor" opacity="0.15" />
                ))}
                {labels.map((label, i) => {
                    const p = xy(i, 96),
                        end = xy(i, 116);
                    return (
                        <g key={i}>
                            <line x1={260} y1={130} x2={p.x} y2={p.y} stroke="currentColor" opacity="0.15" />
                            <text
                                x={end.x}
                                y={end.y}
                                textAnchor={end.x < 259 ? 'end' : end.x > 261 ? 'start' : 'middle'}
                            >
                                {tLabel(label)}
                            </text>
                        </g>
                    );
                })}
                {datasets.map((ds, d) => {
                    // Missing radar values intentionally render as zero.
                    const ps = labels.map((_, i) => xy(i, (Math.max(0, ds.data?.[i] ?? 0) / peak) * 96));
                    return (
                        <g key={d}>
                            <polygon
                                points={ps.map((p) => `${p.x},${p.y}`).join(' ')}
                                fill={color(ds, d)}
                                fillOpacity="0.15"
                                stroke={color(ds, d)}
                                strokeWidth="2"
                            >
                                <title>{labels.map((label, i) => markTitle(label, ds, ds.data?.[i])).join('; ')}</title>
                            </polygon>
                            {ps.map((p, i) => (
                                <circle key={i} cx={p.x} cy={p.y} r={3} fill={color(ds, d)}>
                                    <title>{markTitle(labels[i], ds, ds.data?.[i])}</title>
                                </circle>
                            ))}
                        </g>
                    );
                })}
            </>
        );
    } else if (chartType === 'line' || chartType === 'area') {
        drawing = (
            <>
                {yAxis}
                {datasets.map((ds, d) => {
                    const segments: { x: number; y: number; i: number }[][] = [];
                    let segment: { x: number; y: number; i: number }[] = [];
                    labels.forEach((_, i) => {
                        const v = ds.data?.[i];
                        if (numeric(v)) segment.push({ x: categoryX(i), y: y(v), i });
                        else if (segment.length) {
                            segments.push(segment);
                            segment = [];
                        }
                    });
                    if (segment.length) segments.push(segment);
                    return (
                        <g key={d}>
                            {segments.map((ps, s) => {
                                const coords = ps.map((p) => `${p.x},${p.y}`).join(' ');
                                return (
                                    <g key={s}>
                                        {chartType === 'area' && (
                                            <polygon
                                                points={`${ps[0].x},${y(0)} ${coords} ${ps[ps.length - 1].x},${y(0)}`}
                                                fill={color(ds, d)}
                                                fillOpacity="0.15"
                                            >
                                                <title>
                                                    {ps
                                                        .map((p) => markTitle(labels[p.i], ds, ds.data?.[p.i]))
                                                        .join('; ')}
                                                </title>
                                            </polygon>
                                        )}
                                        <polyline points={coords} fill="none" stroke={color(ds, d)} strokeWidth="2">
                                            <title>
                                                {ps.map((p) => markTitle(labels[p.i], ds, ds.data?.[p.i])).join('; ')}
                                            </title>
                                        </polyline>
                                        {ps.map((p) => (
                                            <circle key={p.i} cx={p.x} cy={p.y} r={3} fill={color(ds, d)}>
                                                <title>{markTitle(labels[p.i], ds, ds.data?.[p.i])}</title>
                                            </circle>
                                        ))}
                                    </g>
                                );
                            })}
                        </g>
                    );
                })}
                {labels.map((label, i) => (
                    <text key={i} x={categoryX(i)} y={bottom + 18} textAnchor="middle">
                        {tLabel(label)}
                    </text>
                ))}
                {axisTitles}
            </>
        );
    } else {
        const rowHeight = 22 + Math.max(1, datasets.length) * 14;
        height = Math.max(100, labels.length * rowHeight + 70);
        const bx = (v: number) => left + ((v / 2 - min / 2) / (max / 2 - min / 2)) * (right - left);
        drawing = (
            <>
                <line x1={bx(0)} x2={bx(0)} y1={10} y2={height - 55} stroke="currentColor" opacity="0.4" />
                {labels.map((label, i) => (
                    <g key={i}>
                        <text x={left} y={i * rowHeight + 15}>
                            {tLabel(label)}
                        </text>
                        {datasets.map((ds, d) => {
                            const value = ds.data?.[i];
                            if (!numeric(value)) return null;
                            const by = i * rowHeight + 22 + d * 14;
                            return (
                                <g key={d}>
                                    <rect
                                        x={Math.min(bx(0), bx(value))}
                                        y={by}
                                        width={Math.abs(bx(value) - bx(0))}
                                        height={datasets.length === 1 ? 8 : 6}
                                        rx={3}
                                        fill={color(ds, d)}
                                    >
                                        <title>{markTitle(label, ds, value)}</title>
                                    </rect>
                                    {datasets.length === 1 && (
                                        <text x={right} y={i * rowHeight + 15} textAnchor="end">
                                            {number(value)}
                                        </text>
                                    )}
                                </g>
                            );
                        })}
                    </g>
                ))}
                {ticks(min, max).map((v, i) => (
                    <text key={i} x={bx(v)} y={height - 32} textAnchor="middle">
                        {tick(v, min, max)}
                    </text>
                ))}
                {chart.x_label && (
                    <text x={260} y={height - 10} textAnchor="middle">
                        {tLabel(chart.x_label)}
                    </text>
                )}
                {chart.y_label && (
                    <text transform={`translate(13 ${height / 2}) rotate(-90)`} textAnchor="middle">
                        {tLabel(chart.y_label)}
                    </text>
                )}
            </>
        );
    }
    const headers = pointChart
        ? [
              t('chartDataset'),
              t('chartLabel'),
              chart.x_label ? tLabel(chart.x_label) : 'X',
              chart.y_label ? tLabel(chart.y_label) : 'Y',
              ...(chartType === 'bubble' ? [t('chartSize')] : []),
          ]
        : [t('chartLabel'), ...datasets.map((ds) => tLabel(ds.label))];
    const rows = pointChart
        ? points.flatMap((ps, d) =>
              ps.map((p) => [
                  tLabel(datasets[d].label),
                  p.label ? tLabel(p.label) : '—',
                  number(p.x),
                  number(p.y),
                  ...(chartType === 'bubble' ? [number(Math.max(0, p.r ?? 0))] : []),
              ]),
          )
        : labels.map((label, i) => [tLabel(label), ...datasets.map((ds) => number(ds.data?.[i]))]);
    const accessibleTitle = title ? `${title}: ${summary}` : summary;
    return (
        <div className="text-slate-600 dark:text-slate-300">
            <svg
                role="img"
                direction="ltr"
                aria-label={accessibleTitle}
                viewBox={`0 0 520 ${height}`}
                className="w-full"
                style={{ fontSize: 11, fill: 'currentColor' }}
            >
                {drawing}
            </svg>
            {(radial || datasets.length > 1) && (
                <ul className="mt-3 flex flex-wrap gap-x-4 gap-y-2 text-xs">
                    {(radial
                        ? labels.map((label, i) => ({
                              label: tLabel(label),
                              color: PALETTE[i % PALETTE.length],
                              value: number(first?.data?.[i]),
                          }))
                        : datasets.map((ds, i) => ({ label: tLabel(ds.label), color: color(ds, i), value: '' }))
                    ).map((entry, i) => (
                        <li key={i} className="flex items-center gap-2">
                            <span
                                aria-hidden="true"
                                className="h-2.5 w-2.5 rounded-full"
                                style={{ backgroundColor: entry.color }}
                            />
                            <span>{entry.label}</span>
                            {entry.value && <span className="ms-1 tabular-nums">{entry.value}</span>}
                        </li>
                    ))}
                </ul>
            )}
            <button
                type="button"
                aria-label={`${t(showData ? 'chartHideData' : 'chartShowData')}${title ? `: ${title}` : ''}`}
                aria-expanded={showData}
                aria-controls={tableId}
                onClick={() => setShowData((v) => !v)}
                className="mt-3 rounded text-xs font-medium text-cyan-700 hover:underline focus-visible:outline-2 dark:text-cyan-400"
            >
                {t(showData ? 'chartHideData' : 'chartShowData')}
            </button>
            <div
                id={tableId}
                hidden={!showData}
                role="region"
                aria-label={accessibleTitle}
                tabIndex={0}
                className="mt-2 overflow-x-auto focus-visible:outline-2 rounded border border-slate-200 dark:border-slate-700"
            >
                <table className="w-full whitespace-nowrap text-start text-xs">
                    {title && <caption className="sr-only">{title}</caption>}
                    <thead className="bg-slate-50 dark:bg-slate-800">
                        <tr>
                            {headers.map((h, i) => (
                                <th key={i} scope="col" className="px-3 py-2 text-start font-semibold">
                                    {h}
                                </th>
                            ))}
                        </tr>
                    </thead>
                    <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                        {rows.map((row, i) => (
                            <tr key={i}>
                                {row.map((cell, j) =>
                                    j === 0 ? (
                                        <th key={j} scope="row" className="px-3 py-2 text-start font-normal">
                                            <bdi>{cell}</bdi>
                                        </th>
                                    ) : (
                                        <td key={j} className="px-3 py-2">
                                            <bdi>{cell}</bdi>
                                        </td>
                                    ),
                                )}
                            </tr>
                        ))}
                    </tbody>
                </table>
            </div>
        </div>
    );
}
