package gl

// The fragment shader evaluates the same formulas as gfx/soft.
const vertexSrc = `#version 330 core
layout(location=0) in vec4 aM;
layout(location=1) in vec4 aT;    // e, f, kind, param
layout(location=2) in vec4 aRect;
layout(location=3) in vec4 aRX;
layout(location=4) in vec4 aRY;
layout(location=5) in vec4 aAux;
layout(location=6) in vec4 aColor;
layout(location=7) in vec4 aGrad;
layout(location=8) in vec4 aMisc; // ramp, repeat, opacity, side
layout(location=9) in vec4 aClipRect;
layout(location=10) in vec4 aClipM;
layout(location=11) in vec4 aClipT; // e, f, radius, on
layout(location=12) in vec4 aScissor;
uniform vec2 uSize;
out vec2 vPos;
out vec2 vClip;
flat out vec4 vInfo; // kind, param, px, clip px
flat out vec4 vRect;
flat out vec4 vRX;
flat out vec4 vRY;
flat out vec4 vAux;
flat out vec4 vColor;
flat out vec4 vGrad;
flat out vec4 vMisc;
flat out vec4 vClipRect;
flat out vec2 vClipInfo;
flat out vec4 vScissor;
void main() {
	float det = aM.x * aM.w - aM.y * aM.z;
	float px = det == 0.0 ? 1.0 : 1.0 / sqrt(abs(det));
	vec4 r = vec4(aRect.xy, aRect.xy + aRect.zw);
	int kind = int(aT.z);
	if (kind == 2) r += vec4(-3, -3, 3, 3) * aT.w;
	if (kind == 3) r = aAux;
	if (kind != 6) r += vec4(-1, -1, 1, 1) * px;
	vec2 p = vec2((gl_VertexID & 1) == 0 ? r.x : r.z, gl_VertexID < 2 ? r.y : r.w);
	vec2 d = vec2(aM.x * p.x + aM.z * p.y, aM.y * p.x + aM.w * p.y) + aT.xy;
	if (aM.y == 0.0 && aM.z == 0.0 && aM.x > 0.0 && aM.w > 0.0) {
		d = clamp(d, aScissor.xy, max(aScissor.xy, aScissor.zw));
		p = (d - aT.xy) / vec2(aM.x, aM.w);
	}
	vPos = p;
	vClip = vec2(aClipM.x * d.x + aClipM.z * d.y, aClipM.y * d.x + aClipM.w * d.y) + aClipT.xy;
	vInfo = vec4(aT.zw, px, sqrt(abs(aClipM.x * aClipM.w - aClipM.y * aClipM.z)));
	vRect = vec4(aRect.xy, aRect.xy + aRect.zw);
	vRX = aRX; vRY = aRY; vAux = aAux; vColor = aColor; vGrad = aGrad; vMisc = aMisc;
	vClipRect = vec4(aClipRect.xy, aClipRect.xy + aClipRect.zw);
	vClipInfo = aClipT.zw;
	vScissor = aScissor;
	gl_Position = det == 0.0 ? vec4(2, 2, 0, 1) : vec4(d.x / uSize.x * 2.0 - 1.0, 1.0 - d.y / uSize.y * 2.0, 0, 1);
}`

const fragmentSrc = `#version 330 core
in vec2 vPos;
in vec2 vClip;
flat in vec4 vInfo;
flat in vec4 vRect;
flat in vec4 vRX;
flat in vec4 vRY;
flat in vec4 vAux;
flat in vec4 vColor;
flat in vec4 vGrad;
flat in vec4 vMisc;
flat in vec4 vClipRect;
flat in vec2 vClipInfo;
flat in vec4 vScissor;
uniform vec2 uSize;
uniform vec2 uImageSize; // may be larger than the texture
uniform sampler2D uMask;
uniform sampler2D uImage;
uniform sampler2D uRamps;
out vec4 color;

int corner(vec2 p, vec2 c) {
	if (p.y < c.y) return p.x < c.x ? 0 : 1;
	return p.x >= c.x ? 2 : 3;
}

float coverage(vec2 p, vec4 r, vec4 rx, vec4 ry, float px) {
	if (r.z <= r.x || r.w <= r.y) return 0.0;
	int c = corner(p, (r.xy + r.zw) / 2.0);
	vec2 rad = vec2(rx[c], ry[c]);
	vec2 u = max(r.xy - p, p - r.zw) + rad;
	if (rad.x > 0.0 && rad.y > 0.0 && u.x > 0.0 && u.y > 0.0) {
		float d;
		if (rad.x == rad.y) {
			d = length(u) - rad.x;
		} else {
			float k = length(u / rad);
			d = (k - 1.0) * k / max(1e-6, length(u / (rad * rad)));
		}
		return clamp(0.5 - d / px, 0.0, 1.0);
	}
	vec2 e = clamp((p - r.xy) / px + 0.5, 0.0, 1.0) + clamp((r.zw - p) / px + 0.5, 0.0, 1.0) - 1.0;
	return max(0.0, e.x) * max(0.0, e.y);
}

vec2 erf2(vec2 x) {
	vec2 s = sign(x), a = abs(x);
	vec2 v = 1.0 + (0.278393 + (0.230389 + 0.078108 * (a * a)) * a) * a;
	v *= v;
	return s - s / (v * v);
}

float blurred(vec2 p, vec4 r, vec4 rad4, float sigma, float px) {
	if (sigma < 0.1 * px) return coverage(p, r, rad4, rad4, px);
	if (r.z <= r.x || r.w <= r.y) return 0.0;
	vec2 c = (r.xy + r.zw) / 2.0, h = (r.zw - r.xy) / 2.0;
	float rad = rad4[corner(p, c)];
	p -= c;
	float lo = max(-3.0 * sigma, p.y - h.y), hi = min(3.0 * sigma, p.y + h.y);
	if (lo >= hi) return 0.0;
	float stp = (hi - lo) / 4.0, k = 0.70710678 / sigma, sum = 0.0;
	for (int i = 0; i < 4; i++) {
		float t = lo + stp * (float(i) + 0.5);
		float d = min(h.y - rad - abs(p.y - t), 0.0);
		float w = h.x - rad + sqrt(max(0.0, rad * rad - d * d));
		float g = exp(-t * t / (2.0 * sigma * sigma)) / (2.5066283 * sigma);
		vec2 e = erf2(vec2(p.x + w, p.x - w) * k);
		sum += (e.x - e.y) / 2.0 * g * stp;
	}
	return clamp(sum, 0.0, 1.0);
}

int side(vec2 p) {
	vec4 d = vec4(p.y - vRect.y, vRect.z - p.x, vRect.w - p.y, p.x - vRect.x);
	vec4 w = vec4(vAux.y - vRect.y, vRect.z - vAux.z, vRect.w - vAux.w, vAux.x - vRect.x);
	float best = 1e30;
	int at = 0;
	for (int i = 0; i < 4; i++) {
		if (w[i] > 0.0 && d[i] / w[i] < best) { best = d[i] / w[i]; at = i + 1; }
	}
	return at;
}

vec4 paint(int kind) {
	if (kind == 0) return vColor;
	float t;
	if (kind == 1) {
		t = dot(vPos - vGrad.xy, vGrad.zw);
	} else if (kind == 2) {
		t = length((vPos - vGrad.xy) * vGrad.zw);
	} else {
		t = fract(atan(vPos.x - vGrad.x, vGrad.y - vPos.y) / 6.28318530718 - vGrad.z) * vGrad.w;
	}
	if (vMisc.y > 0.0) t = fract(t);
	return texelFetch(uRamps, ivec2(clamp(int(t * 512.0), 0, 511), int(vMisc.x)), 0) * vMisc.z;
}

void main() {
	vec2 dev = vec2(gl_FragCoord.x, uSize.y - gl_FragCoord.y);
	int kind = int(vInfo.x), param = int(vInfo.y);
	float px = vInfo.z;
	// Derivatives have to be taken before any branch.
	vec2 uv = vAux.xy + (vPos - vRect.xy) / (vRect.zw - vRect.xy) * (vAux.zw - vAux.xy);
	vec2 dx = dFdx(uv), dy = dFdy(uv);
	if (kind == 6) {
		color = texelFetch(uImage, ivec2(gl_FragCoord.xy), 0) * vMisc.z;
		return;
	}
	if (dev.x < vScissor.x || dev.y < vScissor.y || dev.x > vScissor.z || dev.y > vScissor.w) discard;
	float cov = 1.0;
	vec4 c = vColor;
	if (kind == 0) {
		cov = coverage(vPos, vRect, vRX, vRY, px);
		c = paint(param);
	} else if (kind == 1) {
		vec4 l = vec4(vAux.x - vRect.x, vRect.z - vAux.z, vRect.z - vAux.z, vAux.x - vRect.x);
		vec4 t = vec4(vAux.y - vRect.y, vAux.y - vRect.y, vRect.w - vAux.w, vRect.w - vAux.w);
		cov = coverage(vPos, vRect, vRX, vRY, px) * (1.0 - coverage(vPos, vAux, max(vec4(0), vRX - l), max(vec4(0), vRY - t), px));
		if (vMisc.w > 0.0 && side(vPos) != int(vMisc.w)) discard;
	} else if (kind == 2) {
		cov = (1.0 - coverage(vPos, vAux, vRY, vRY, px)) * blurred(vPos, vRect, vRX, vInfo.y, px);
	} else if (kind == 3) {
		cov = coverage(vPos, vAux, vRY, vRY, px) * (1.0 - blurred(vPos, vRect, vRX, vInfo.y, px));
	} else if (kind == 4) {
		if (uv.x < vAux.x - 0.5 || uv.y < vAux.y - 0.5 || uv.x > vAux.z + 0.5 || uv.y > vAux.w + 0.5) discard;
		cov = texture(uMask, uv / vec2(textureSize(uMask, 0))).r;
		c = paint(param);
	} else {
		cov = coverage(vPos, vRect, vRX, vRY, px);
		vec2 size = uImageSize;
		if (vMisc.y == 0.0) uv = clamp(uv, min(vAux.xy, vAux.zw) + 0.5, max(vAux.xy, vAux.zw) - 0.5);
		c = textureGrad(uImage, uv / size, dx / size, dy / size) * vMisc.z;
	}
	if (vClipInfo.y > 0.0) cov *= coverage(vClip, vClipRect, vec4(vClipInfo.x), vec4(vClipInfo.x), vInfo.w);
	if (cov <= 0.002) discard;
	color = c * cov;
}`
