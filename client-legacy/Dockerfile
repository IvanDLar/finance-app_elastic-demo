FROM node:22-alpine AS build
ARG VITE_API_BASE_URL
ARG VITE_OTEL_EXPORTER_OTLP_TRACES_ENDPOINT
ENV VITE_API_BASE_URL=$VITE_API_BASE_URL
ENV VITE_OTEL_EXPORTER_OTLP_TRACES_ENDPOINT=$VITE_OTEL_EXPORTER_OTLP_TRACES_ENDPOINT
WORKDIR /app
COPY package.json package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY . .
RUN npm run build

FROM nginx:1.27-alpine
COPY nginx.conf /etc/nginx/conf.d/default.conf
COPY --from=build /app/dist /usr/share/nginx/html
EXPOSE 80
