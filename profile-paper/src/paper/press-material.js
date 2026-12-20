import { BackSide, MeshPhongMaterial, Vector2 } from 'three';

// Local coordinates in CSS pixels, measured from the head of the roll.
// None of the light field depends on the length of the report: appending
// rows to a cached sheet must leave previously printed fibres in place.
const surface = /* glsl */ `
varying vec2 printUV;
uniform vec2 sheetSize;
uniform sampler2D paperInk;
uniform sampler2D fibres;
uniform float paperInkAmount;
uniform float night;

float bell(float d, float radius) {
  float t = d / radius;
  return exp2(-t*t);
}

// Signed slopes of a narrow compressed furrow, the two unequal rounded
// shoulders and the long camber remaining in the folded stock.
float ridge(float q, float span) {
  float d = q / span;
  return .40 * d * bell(d, 1.52)
       - .066 * (d + 1.3) * bell(d + 1.3, 6.0)
       - .0043 * d * bell(d, 38.0);
}

vec2 slopes(vec2 p, vec2 fibre, vec2 warp) {
  float spine = p.x - sheetSize.x * .5 + .94*sin(p.y*.009)
              + .38*sin(p.y*.041) + warp.x*.69 + fibre.x*.32;
  float crossFold = p.y - min(570., sheetSize.x*.40) + 1.4*sin(.008*p.x)
                  + .67*sin(.029*p.x) + warp.y*.8 + fibre.y*.36;
  float flex = .93 + .15*sin(p.y*.027) + .23*warp.y;
  float joint = bell(crossFold, 73.);
  vec2 slope = vec2(ridge(spine, flex + joint*.72),
                    ridge(crossFold, 1.6 + .26*sin(.018*p.x))*.66);
  // Local buckling fans out from the broken fibres at the intersection.
  float wrinkle = crossFold - spine * .31 + 4.*warp.x;
  slope.y += .074*wrinkle*bell(wrinkle, 4.)*bell(spine, 92.);
  slope.x += .025*(spine + crossFold*.23)*bell(spine + crossFold*.23, 6.)*joint;
  // Wide rolls near the guillotined edges catch the raking window light.
  vec2 edge = vec2(min(p.x, sheetSize.x-p.x), p.y);
  slope.x += sign(sheetSize.x*.5-p.x) * (.19+.08*sin(p.y*.018)) * bell(edge.x, 23.);
  slope.y += (.10 + .07*sin(p.x*.026))*bell(edge.y, 29.);
  return slope;
}
`;

const stock = /* glsl */ `
  #include <map_fragment>
  vec2 p = vec2(printUV.x, 1.-printUV.y)*sheetSize;
  vec2 ply = texture2D(normalMap, vNormalMapUv).xy * 2. - 1.;
  // Two long wavelengths of the scan break up the repeat of the fine tooth.
  vec2 broadUV = mat2(.018,.018,-.018,.018) * vNormalMapUv;
  vec2 warp = texture2D(normalMap, broadUV + .37).xy*2.-1.;
  vec2 floc = texture2D(normalMap, vNormalMapUv*.156 + .68).xy*2.-1.;
  vec2 slope = slopes(p, ply, warp);
  float edge = min(min(p.x, sheetSize.x - p.x), p.y);
  float deckle = edge - (2.5 + 1.12*ply.x + .93*warp.y + .45*floc.x);
  if (deckle < 0.) discard;
  float pulp = texture2D(specularMap, vSpecularMapUv*.061 + warp*.001).r - .5;
  float grain = dot(floc,vec2(.028,.022)) + dot(warp,vec2(.025,.027)) + .067*pulp;
  float windowLight = .031 - .092*printUV.x + .016*sin(.008*p.y + warp.x);
  float rim = .13*bell(deckle-.58,.57) - .11*bell(deckle-1.68,.89);
  float density = .96 + grain + windowLight + rim;
  density -= .064 * bell(p.x - sheetSize.x*.5 + .94*sin(p.y*.009) + .38*sin(p.y*.041) + warp.x*.69, 1.18);
  diffuseColor.rgb *= vec3(1.,.983,.966)*density;
  if (night > .5) diffuseColor.rgb = vec3(.016,.014,.012)*(density+grain*2.2+rim);
  if (paperInkAmount > 0.) {
    // A subpixel change in deposition follows the fibre normal instead
    // of a second, visibly displaced copy of the letter.
    vec4 stamp = texture2D(paperInk, printUV + .14*ply/sheetSize);
    vec3 pigment = stamp.rgb * (1.+grain*1.25);
    #ifdef FLIP_SIDED
      // Thin newsprint transmits a muted, reversed impression. Ink from
      // the other face is also visible in the broad blank margins.
      vec4 verso = texture2D(paperInk, vec2(1.-printUV.x, printUV.y), 1.);
      diffuseColor.rgb *= vec3(.956,.950,.936);
      diffuseColor.rgb = mix(diffuseColor.rgb, verso.rgb, .12*verso.a);
    #endif
    diffuseColor.rgb = mix(diffuseColor.rgb, pigment, stamp.a * paperInkAmount);
  }
`;

// In the flat view the transparent plate lies over native HTML. Only when
// bending do we print it here, in the same sRGB space and at the same pitch.
const deposit = /* glsl */ `
  #include <colorspace_fragment>
  if (paperInkAmount > 0.) {
    vec4 grit = texture2D(fibres, vec2(p.x, -p.y) / 384.);
    gl_FragColor.rgb += (grit.rgb - gl_FragColor.rgb * grit.a) * mix(1., .39, night);
  }
`;

export function pressMaterial(side, uniforms, amount) {
  const material = new MeshPhongMaterial({
    side, color: 0xffffff, specular: 0x090807, shininess: 7,
    normalScale: new Vector2(.14, .14),
  });
  material.customProgramCacheKey = () => 'press-' + side;
  material.onBeforeCompile = shader => {
    Object.assign(shader.uniforms, uniforms, { paperInkAmount: amount });
    shader.vertexShader = 'varying vec2 printUV;\n' + shader.vertexShader
      .replace('#include <uv_vertex>', '#include <uv_vertex>\nprintUV = uv;');
    if (side === BackSide) {
      shader.vertexShader = shader.vertexShader.replace('#include <begin_vertex>',
        '#include <begin_vertex>\ntransformed -= normal * .003;');
    }
    shader.fragmentShader = surface + shader.fragmentShader
      .replace('#include <map_fragment>', stock)
      .replace('#include <normal_fragment_maps>', `
        #include <normal_fragment_maps>
        normal = normalize(normal + tbn * vec3(slope, 0.));
      `)
      .replace('#include <colorspace_fragment>', deposit);
  };
  return material;
}
