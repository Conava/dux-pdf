#version 450

// A part of the page, multiplied with a tint: white takes its color and black stays black.
// Compiled with: qsb --qt6 -o field_tint.frag.qsb field_tint.frag

layout(location = 0) in vec2 qt_TexCoord0;
layout(location = 0) out vec4 fragColor;

layout(std140, binding = 0) uniform buf {
    mat4 qt_Matrix;
    float qt_Opacity;
    // premultiplied
    vec4 tint;
    vec2 pixels;
    float round;
} ubuf;

layout(binding = 1) uniform sampler2D source;

void main() {
    vec3 multiplied = texture(source, qt_TexCoord0).rgb * (vec3(1.0 - ubuf.tint.a) + ubuf.tint.rgb);
    float inside = 1.0;
    if (ubuf.round > 0.5) {
        vec2 from = (qt_TexCoord0 - 0.5) * ubuf.pixels;
        inside = clamp(0.5 - (length(from) - min(ubuf.pixels.x, ubuf.pixels.y) / 2.0), 0.0, 1.0);
    }
    fragColor = vec4(multiplied, 1.0) * inside * ubuf.qt_Opacity;
}
