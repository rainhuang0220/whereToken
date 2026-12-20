import { CSS_PIXELS_PER_UNIT as PIXELS_PER_UNIT } from '../scene/crease-memory.js';
import { ShadowMaterial, Vector3 } from 'three';

// The original document stays in place behind this pass. The desk is
// exposed only past the tangent where the paper lifts away. Everywhere
// else only the soft cast shadow is composited over native ink.
export function pressGround(night) {
  const axis = { value: new Vector3() };
  const material = new ShadowMaterial({ opacity: .18 });
  material.userData.axis = axis;
  material.onBeforeCompile = shader => {
    Object.assign(shader.uniforms, { axis, night });
    shader.vertexShader = 'varying float distanceToLift;\nuniform vec3 axis;\n' + shader.vertexShader
      .replace('#include <begin_vertex>', `
        #include <begin_vertex>
        distanceToLift = dot(vec3(position.xy, 1.), axis);
      `);
    shader.fragmentShader = 'varying float distanceToLift;\nuniform float night;\n' + shader.fragmentShader
      .replace('#include <colorspace_fragment>', `
        float d = distanceToLift;
        float occlusion = gl_FragColor.a;
        if (d > 0.) {
          vec3 desk = mix(vec3(.688, .656, .607), vec3(.062, .058, .054), night);
          float contact = .19 * exp2(-d*4.) + .072 * exp2(-d*.75);
          gl_FragColor = vec4(desk * (1.-contact-occlusion), 1.);
        } else {
          gl_FragColor = vec4(0.,0.,0., occlusion);
        }
      `);
  };
  return material;
}

// Bound both the sheet and its shadow. Quantize to avoid reallocating a
// render target for each pointer sample. A narrow bend never needs a
// page-sized transparent bitmap, including on high-DPI screens.
export function motionPatch(sheet, layout, offset, ground, light, software) {
  const { width, viewportHeight: height } = layout;
  const { nx, ny, depth, origin } = sheet.hinge;
  const radius = sheet.bandWidth * .5;
  ground.userData.axis.value.set(nx, ny, depth + radius - nx * origin.x - ny * origin.y);
  const { position, uv } = sheet.renderGeometry.attributes;
  let x0 = width, y0 = height, x1 = 0, y1 = 0;
  const include = (x,y) => {
    x0 = Math.min(x0, x);
    x1 = Math.max(x1, x);
    y0 = Math.min(y0, y);
    y1 = Math.max(y1, y);
  };
  // PressSheet writes the untouched polygon first, then clipped strips.
  for (let i = sheet.fixedVertices; i < sheet.activeVertices; i++) {
    const x = position.getX(i)*PIXELS_PER_UNIT + width/2;
    const y = (sheet.height/2 - position.getY(i))*PIXELS_PER_UNIT - offset;
    const shadow = (position.getZ(i) + .045)*PIXELS_PER_UNIT/light.z;
    include(x, y);
    include(x - light.x*shadow, y + light.y*shadow);
    include(uv.getX(i)*width, (1-uv.getY(i))*layout.height - offset);
  }
  const pad = 24;
  const span = (n, extent) => Math.min(extent, Math.ceil((Math.max(0,n) + pad)/192)*192);
  const w = span(nx < 0 ? x1 : width-x0, width);
  const h = !ny ? height : span(ny > 0 ? y1 : height-y0, height);
  const x = nx < 0 ? 0 : width-w, y = ny >= 0 ? 0 : height-h;
  // Full pitch for the resting impression. Only the moving part has
  // a fill-rate budget; the large stationary portion remains native.
  const budget = software ? 110000 : 900000;
  const scale = sheet.phase === 'latched' ? layout.scale : Math.min(layout.scale, Math.sqrt(budget/(w*h)));
  return { x, y, width: w, height: h, w: Math.floor(w*scale), h: Math.floor(h*scale) };
}

// The hidden part of the original page and its turned flap share a
// straight hinge. Their outer envelope, excluding the soft cast shadow,
// is the only part of the locked sheet that can be grabbed in place of
// native controls. Use the actual rolled silhouette at the free edge.
export function turnedOutline(sheet) {
  const { position, uv } = sheet.renderGeometry.attributes;
  const points = [];
  for (let i = sheet.fixedVertices; i < sheet.activeVertices; ++i) {
    points.push([position.getX(i) + sheet.width/2, sheet.height/2 - position.getY(i)]);
    points.push([uv.getX(i)*sheet.width, (1-uv.getY(i))*sheet.height]);
  }
  points.sort(([x,y], [a,b]) => x-a || y-b);
  function chain(points) {
    const result = [];
    for (const p of points) {
      while (result.length > 1) {
        const a = result.at(-2), b = result.at(-1);
        if ((b[0]-a[0])*(p[1]-a[1]) > (b[1]-a[1])*(p[0]-a[0])) break;
        result.pop();
      }
      result.push(p);
    }
    result.pop();
    return result;
  }
  return [...chain(points), ...chain(points.reverse())].map(([x,y]) =>
    [Math.round(x*PIXELS_PER_UNIT), Math.round(y*PIXELS_PER_UNIT)]);
}
