FROM node:24-bookworm-slim
WORKDIR /app
COPY package.json pnpm-lock.yaml pnpm-workspace.yaml ./
COPY apps/web/package.json ./apps/web/
RUN corepack enable && pnpm install --frozen-lockfile
COPY apps/web ./apps/web
CMD ["pnpm", "--filter", "web", "dev", "--host", "0.0.0.0", "--strictPort"]
