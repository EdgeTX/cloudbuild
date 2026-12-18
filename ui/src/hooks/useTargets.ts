import { useContext } from "react";
import { AuthContext, AuthContextType } from "./useAuthenticated";
import { useQuery } from "@tanstack/react-query";

interface Release {
  sha: string;
  exclude_targets?: string[];
  // flag name -> values not supported by this release
  exclude_flags?: Record<string, string[]>;
}

interface Tag {
  flags: Record<string, string[]>;
}

interface TargetFlag {
  values: string[]
}

interface Target {
  description: string;
  tags: string[];
}

interface Targets {
  releases: Record<string, Release>;
  flags: Record<string, TargetFlag>;
  tags: Record<string, Tag>;
  targets: Record<string, Target>;
}

function useTargets() {
  const { token } = useContext(AuthContext) as AuthContextType;

  const { isLoading, error, data } = useQuery<Targets, Error>({
    queryKey: ["targets", { token }],
    queryFn: async () => {
      let response: Response;
      try {
        response = await fetch(
          "api/targets",
          {
            headers: {
              "Authorization": `Bearer ${token}`,
              "Content-Type": "application/json",
            },
          },
        );
      } catch (err) {
        throw new Error("Oops! Could not fetch targets", { cause: err });
      }

      if (!response.ok) {
        throw new Error(
          "Oops! An error occurred while retrieving targets data",
        );
      }

      return await response.json();
    },
  });

  return { isLoading, error, targets: data};
}

export type { Release, Tag, Target, Targets, TargetFlag };
export { useTargets };
